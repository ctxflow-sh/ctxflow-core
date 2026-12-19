//go:build integration

package analytics

import (
	"slices"
	"strconv"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// titledTurn is one turn of the conversation session that declares title and makes one tool call, hour hours after t0.
func titledTurn(n, hour int, session, title string) map[string]any {
	identity := []harness.KeyValue{
		harness.Attribute("user.id", "alice"), harness.Attribute("session.id", session),
		harness.Attribute("ctxflow.conversation.title", title),
	}
	with := func(extra ...harness.KeyValue) []harness.KeyValue { return append(slices.Clone(identity), extra...) }
	return harness.ExportOf(harness.ServiceResourceSpans("title-agent",
		turnSpan(n, hour, 1, 0, "agent.turn", 0, 9000, with(harness.Attribute("ctxflow.agent.operation", "invoke"))...),
		turnSpan(n, hour, 2, 1, "agent.tool_call", 1000, 1800, with(
			harness.Attribute("ctxflow.tool.name", "lookup"), harness.Attribute("ctxflow.tool.kind", "tool"),
			harness.Attribute("ctxflow.tool.status", "OK"))...)))
}

func TestConversationTitleNewest(t *testing.T) {
	s := harness.StartServer(t)
	t.Run("both screens show the title declared by the span received last (arrival order, not event time)", func(t *testing.T) {
		tenant := harness.SeedTenant(t, "title-newest")
		owner := harness.Credential{Cookie: harness.SeedSession(t, tenant)}
		for _, body := range []map[string]any{
			// Conversation "in-order": the older title arrives first.
			titledTurn(1, 0, "conv-in-order", "Old title"), titledTurn(2, 1, "conv-in-order", "New title"),
			// Conversation "reversed": the title of the later event arrives first, the older one arrives last.
			titledTurn(3, 1, "conv-reversed", "New title"), titledTurn(4, 0, "conv-reversed", "Old title"),
		} {
			harness.IngestOK(t, s, tenant.Secret, body)
		}

		env := "/api/v1/environments/" + tenant.EnvironmentID
		list := harness.GetJSON[struct{ Items []conversationRow }](t, s, owner, env+"/conversations?"+harness.Window+"&limit=100")
		calls := harness.GetJSON[struct{ Items []callRow }](t, s, owner, env+"/actions/calls?"+harness.Window+"&limit=100")

		for _, want := range []struct{ key, title string }{{"conv-in-order", "New title"}, {"conv-reversed", "Old title"}} {
			conversation := harness.Find(t, list.Items, "conversation "+want.key, func(c conversationRow) bool { return c.Key == want.key })
			harness.Equal(t, "list title of "+want.key, harness.Deref(t, conversation.Title, "title of "+want.key), want.title)
			own := slices.DeleteFunc(slices.Clone(calls.Items), func(c callRow) bool { return c.ConversationKey != want.key })
			// One call per turn, and every call shows the conversation's newest title.
			if len(own) != 2 {
				t.Fatalf("%s: %d calls, want 2: %+v", want.key, len(own), own)
			}
			for i, call := range own {
				harness.Equal(t, "actions title of "+want.key+" call "+strconv.Itoa(i), harness.Deref(t, call.ConversationTitle, "conversationTitle"), want.title)
				harness.Equal(t, "conversation ref of the call", call.ConversationRef, conversation.Ref)
			}
		}
	})
}
