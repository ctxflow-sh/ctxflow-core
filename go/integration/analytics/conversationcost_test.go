//go:build integration

package analytics

import (
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestConversationCost(t *testing.T) {
	t.Parallel()
	s := harness.StartServer(t)
	c := &costSuite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("the cost of a conversation adds its turns, the same in every read", c.conversationTotal)
}

func (c *costSuite) conversationTotal(t *testing.T) {
	project := c.project(t, "cost-conversation")
	modelAPrice(t, c, project)
	c.price(t, project, map[string]any{"model": "model-b", "inputUsd": "1", "outputUsd": "3"})
	send := func(trace int, calls ...harness.OTLPSpan) {
		harness.SendCostTurn(t, c.s, project, trace, "", calls...)
	}
	// turns of 0.003, 0.0203 and 0.006
	send(1, chatCall(1, 2, "model-a", harness.TokenUsage(1000, 100)...))
	send(2,
		chatCall(2, 2, "model-a", append(harness.TokenUsage(10000, 500), cacheRead(6000), cacheWrite(1000))...),
		chatCall(2, 3, "model-b", harness.TokenUsage(2000, 100)...))
	send(3, chatCall(3, 2, "model-a", harness.TokenUsage(2000, 200)...))
	c.assertConversation(t, project, 3, harness.AvailableCost("0.0293", 4))

	send(4, chatCall(4, 2, "model-x", harness.TokenUsage(1000, 100)...))
	c.assertConversation(t, project, 4, harness.TurnCost{
		Status: "partial", Amount: new("0.0293"), Currency: "USD", PricedCalls: 4, TotalCalls: 5,
		Reasons: []string{"no_price"},
	})
}

// assertConversation checks the cost of the conversation of turns turns in the list, in Chat (a page of one turn, as the
// total is of every turn), in the context of a turn and in the MCP tool listConversations.
func (c *costSuite) assertConversation(t *testing.T, project harness.Tenant, turns int, want harness.TurnCost) {
	t.Helper()
	viewer := c.w.A.As(harness.RoleViewer)
	ref := harness.ConversationRefOf(t, c.s, viewer, project, harness.CostConversation, turns)

	type conversations struct {
		Items []struct {
			Ref  string            `json:"ref"`
			Cost *harness.TurnCost `json:"cost"`
		} `json:"items"`
	}
	costIn := func(where string, list conversations) {
		t.Helper()
		only := harness.Only(t, list.Items, "conversations "+where)
		harness.Equal(t, "conversation "+where, only.Ref, ref)
		harness.AssertCost(t, harness.Deref(t, only.Cost, "cost "+where), want)
	}
	costIn("of the list", harness.OK[conversations](t,
		harness.Get(t, c.s, viewer, project.API()+"/conversations?"+harness.Window)))
	key := c.w.A.ServiceKeys[harness.RoleViewer]
	costIn("of the MCP tool", harness.ToolJSON[conversations](t, harness.CallTool(t, c.s, key.Secret, "listConversations",
		map[string]string{
			"environmentId": project.EnvironmentID, "from": "1970-01-01T00:00:00Z", "to": "2100-01-01T00:00:00Z",
		})))

	chat := harness.OK[struct {
		Cost *harness.TurnCost `json:"cost"`
	}](t, harness.Get(t, c.s, viewer, project.API()+"/chat?limit=1&conversationRef="+ref))
	harness.AssertCost(t, harness.Deref(t, chat.Cost, "cost of the conversation in Chat"), want)

	detail := harness.ReadCostTurn(t, c.s, viewer, project, 1)
	context := harness.Deref(t, detail.Conversation, "conversation of the turn")
	harness.AssertCost(t, harness.Deref(t, context.Cost, "cost of the conversation of the turn"), want)
}
