//go:build integration

package analytics

import (
	"net/http"
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The expected amounts are written by hand: tokens × USD per 1M tokens, with the cache tokens taken out of the input.

type costSuite struct {
	s *harness.Server
	w *harness.World
}

func TestTurnCost(t *testing.T) {
	t.Parallel()
	s := startCostServer(t)
	c := &costSuite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("two models and cache give the exact amount, the same in every read", c.exactAmount)
	t.Run("a later price does not change the cost of an earlier turn", c.priceHistory)
	t.Run("a turn with calls that have no cost is partial", c.partial)
	t.Run("a turn with no priced call is unavailable, never zero", c.unavailable)
	t.Run("a framework span and a provider span of one call are charged once", c.chargedOnce)
	t.Run("the own price that applies is chosen by provider and date", c.whichOwnPrice)
	t.Run("a price with no cache price charges those tokens as input", c.noCachePrice)
}

// startCostServer starts a server that has a price list with none of the models of the tests: a call with no own price
// has no price, rather than no list to look in.
func startCostServer(t *testing.T) *harness.Server {
	t.Helper()
	list := harness.PriceList(t, time.Now(), harness.NewListPrice("openai", "model-of-no-test", "1"))
	return harness.StartServer(t, harness.BundledList(t, list))
}

// project is a project of organization A of its own, because prices belong to the project.
func (c *costSuite) project(t *testing.T, label string) harness.Tenant {
	t.Helper()
	return harness.SeedProject(t, c.w.A.Tenant, label)
}

func (c *costSuite) price(t *testing.T, project harness.Tenant, body map[string]any) harness.ModelPrice {
	t.Helper()
	return harness.CreateModelPrice(t, c.s, c.w.A.As(harness.RoleOwner), project.ProjectID, body)
}

func modelAPrice(t *testing.T, c *costSuite, project harness.Tenant) harness.ModelPrice {
	t.Helper()
	return c.price(t, project, map[string]any{
		"model": "model-a", "inputUsd": "2", "outputUsd": "10", "cacheReadUsd": "0.5", "cacheWriteUsd": "4",
	})
}

func chatCall(trace, span int, model string, usage ...harness.KeyValue) harness.OTLPSpan {
	return chatCallAt("", trace, span, model, usage...)
}

// chatCallAt is a call by openai of a turn that starts at at.
func chatCallAt(at string, trace, span int, model string, usage ...harness.KeyValue) harness.OTLPSpan {
	return harness.ChatCall(at, trace, span, "openai", model, usage...)
}

func cacheRead(n int) harness.KeyValue {
	return harness.Attribute("gen_ai.usage.cache_read.input_tokens", n)
}

func cacheWrite(n int) harness.KeyValue {
	return harness.Attribute("gen_ai.usage.cache_creation.input_tokens", n)
}

func projectPrice(p harness.ModelPrice) *harness.LinePrice {
	return &harness.LinePrice{
		Source: "project_price", ID: &p.ID, Provider: p.Provider, ValidFrom: p.ValidFrom, InputUsd: p.InputUsd, OutputUsd: p.OutputUsd,
		CacheReadUsd: p.CacheReadUsd, CacheWriteUsd: p.CacheWriteUsd,
	}
}

func (c *costSuite) exactAmount(t *testing.T) {
	project := c.project(t, "cost-exact")
	a := modelAPrice(t, c, project)
	b := c.price(t, project, map[string]any{"model": "model-b", "inputUsd": "1", "outputUsd": "3"})
	harness.SendCostTurn(t, c.s, project, 1, "",
		chatCall(1, 2, "model-a", append(harness.TokenUsage(10000, 500), cacheRead(6000), cacheWrite(1000))...),
		chatCall(1, 3, "model-b", harness.TokenUsage(2000, 100)...))

	detail := harness.ReadCostTurn(t, c.s, c.w.A.As(harness.RoleViewer), project, 1)
	// model-a: 3000×2 + 6000×0.5 + 1000×4 + 500×10 = 0.018; model-b: 2000×1 + 100×3 = 0.0023
	want := harness.AvailableCost("0.0203", 2)
	harness.AssertCost(t, detail.Cost.TurnCost, want)
	harness.Equal(t, "lines, by amount from high to low", detail.Cost.Lines, []harness.CostLine{
		{
			Provider: new("openai"), Model: new("model-a"), Calls: 1, TokensIn: new(10000), TokensOut: new(500),
			TokensCacheRead: new(6000), TokensCacheWrite: new(1000), Amount: new("0.018"), Price: projectPrice(a),
		},
		{
			Provider: new("openai"), Model: new("model-b"), Calls: 1, TokensIn: new(2000), TokensOut: new(100),
			TokensCacheRead: new(0), TokensCacheWrite: new(0), Amount: new("0.0023"), Price: projectPrice(b),
		},
	})
	c.sameInOtherReads(t, project, detail, want)
}

// sameInOtherReads checks the cost of the turn in the turn list, in Chat and in the MCP tool getTurn.
func (c *costSuite) sameInOtherReads(t *testing.T, project harness.Tenant, detail harness.CostTurn, want harness.TurnCost) {
	t.Helper()
	viewer := c.w.A.As(harness.RoleViewer)
	conversation := harness.Deref(t, detail.ConversationRef, "conversationRef")

	list := harness.OK[harness.Page[struct {
		Ref  string            `json:"ref"`
		Cost *harness.TurnCost `json:"cost"`
	}]](t, harness.Get(t, c.s, viewer, project.API()+"/conversations/"+conversation+"/turns"))
	listed := harness.Only(t, list.Items, "turns of the conversation")
	harness.Equal(t, "turn of the list", listed.Ref, detail.Ref)
	harness.AssertCost(t, harness.Deref(t, listed.Cost, "cost in the turn list"), want)

	chat := harness.OK[struct {
		Turns []struct {
			TurnRef string            `json:"turnRef"`
			Cost    *harness.TurnCost `json:"cost"`
		} `json:"turns"`
	}](t, harness.Get(t, c.s, viewer, project.API()+"/chat?conversationRef="+conversation))
	shown := harness.Only(t, chat.Turns, "turns of the chat")
	harness.Equal(t, "turn of the chat", shown.TurnRef, detail.Ref)
	harness.AssertCost(t, harness.Deref(t, shown.Cost, "cost in Chat"), want)

	key := c.w.A.ServiceKeys[harness.RoleViewer]
	tool := harness.ToolJSON[harness.CostTurn](t, harness.CallTool(t, c.s, key.Secret, "getTurn",
		map[string]string{"environmentId": project.EnvironmentID, "turnRef": detail.Ref}))
	harness.Equal(t, "cost of the MCP tool getTurn", tool.Cost, detail.Cost)
}

func (c *costSuite) priceHistory(t *testing.T) {
	project := c.project(t, "cost-history")
	c.price(t, project, map[string]any{"model": "model-a", "inputUsd": "2", "outputUsd": "10"})
	later := c.price(t, project, map[string]any{
		"model": "model-a", "inputUsd": "1", "outputUsd": "10", "validFrom": harness.Day(-228) + "T00:00:00Z",
	})
	harness.SendCostTurn(t, c.s, project, 1, harness.Day(-229)+"T12:00:00Z", chatCallAt(harness.Day(-229)+"T12:00:00Z", 1, 2, "model-a", harness.TokenUsage(1_000_000, 0)...))
	harness.SendCostTurn(t, c.s, project, 2, harness.Day(-228)+"T12:00:00Z", chatCallAt(harness.Day(-228)+"T12:00:00Z", 2, 2, "model-a", harness.TokenUsage(1_000_000, 0)...))

	harness.AssertCost(t, harness.ReadCostTurn(t, c.s, c.w.A.As(harness.RoleViewer), project, 1).Cost.TurnCost, harness.AvailableCost("2", 1))
	harness.AssertCost(t, harness.ReadCostTurn(t, c.s, c.w.A.As(harness.RoleViewer), project, 2).Cost.TurnCost, harness.AvailableCost("1", 1))

	harness.API(t, c.s, c.w.A.As(harness.RoleOwner), http.MethodDelete,
		harness.ModelPricesPath(project.ProjectID)+"/"+later.ID, nil).RequireStatus(t, http.StatusNoContent)

	harness.AssertCost(t, harness.ReadCostTurn(t, c.s, c.w.A.As(harness.RoleViewer), project, 1).Cost.TurnCost, harness.AvailableCost("2", 1))
	harness.AssertCost(t, harness.ReadCostTurn(t, c.s, c.w.A.As(harness.RoleViewer), project, 2).Cost.TurnCost, harness.AvailableCost("2", 1))
}

func (c *costSuite) partial(t *testing.T) {
	project := c.project(t, "cost-partial")
	modelAPrice(t, c, project)
	harness.SendCostTurn(t, c.s, project, 1, "",
		chatCall(1, 2, "model-a", harness.TokenUsage(1000, 100)...),
		chatCall(1, 3, "model-x", harness.TokenUsage(1000, 100)...),
		chatCall(1, 4, "model-a"))

	// 1000×2 + 100×10 = 0.003
	harness.AssertCost(t, harness.ReadCostTurn(t, c.s, c.w.A.As(harness.RoleViewer), project, 1).Cost.TurnCost, harness.TurnCost{
		Status: "partial", Amount: new("0.003"), Currency: "USD", PricedCalls: 1, TotalCalls: 3,
		Reasons: []string{"no_tokens", "no_price"},
	})
}

func (c *costSuite) unavailable(t *testing.T) {
	project := c.project(t, "cost-unavailable")
	modelAPrice(t, c, project)
	harness.SendCostTurn(t, c.s, project, 1, "", chatCall(1, 2, "model-x", harness.TokenUsage(1000, 100)...))
	harness.SendCostTurn(t, c.s, project, 2, "", chatCall(2, 2, "model-a",
		harness.Attribute("gen_ai.usage.input_tokens", 100), cacheRead(500)))

	for trace, reason := range map[int]string{1: "no_price", 2: "inconsistent_tokens"} {
		harness.AssertCost(t, harness.ReadCostTurn(t, c.s, c.w.A.As(harness.RoleViewer), project, trace).Cost.TurnCost, harness.TurnCost{
			Status: "unavailable", Currency: "USD", TotalCalls: 1, Reasons: []string{reason},
		})
	}
}

func (c *costSuite) chargedOnce(t *testing.T) {
	project := c.project(t, "cost-once")
	modelAPrice(t, c, project)
	framework := harness.NewSpan(harness.SpanOptions{
		Name: "generate", Trace: 1, Span: 2, Parent: 1, From: 100, To: 900,
		Attributes: []harness.KeyValue{
			harness.Attribute("openinference.span.kind", "LLM"), harness.Attribute("llm.model_name", "model-a"),
			harness.Attribute("llm.token_count.prompt", 1000), harness.Attribute("llm.token_count.completion", 100),
		},
	})
	for _, row := range []struct {
		name  string
		trace int
		usage []harness.KeyValue
	}{
		{"both spans report the usage", 1, harness.TokenUsage(1000, 100)},
		{"the provider span reports no usage", 2, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			framework["traceId"] = harness.TraceOf(row.trace)
			provider := harness.NewSpan(harness.SpanOptions{
				Name: "chat model-a", Trace: row.trace, Span: 3, Parent: 2, From: 200, To: 800,
				Attributes: append([]harness.KeyValue{
					harness.Attribute("gen_ai.operation.name", "chat"), harness.Attribute("gen_ai.provider.name", "openai"),
					harness.Attribute("gen_ai.request.model", "model-a"),
				}, row.usage...),
			})
			harness.SendCostTurn(t, c.s, project, row.trace, "", framework, provider)

			turn := harness.ReadCostTurn(t, c.s, c.w.A.As(harness.RoleViewer), project, row.trace)
			harness.Equal(t, "tokens in of the turn", turn.TokensIn, new(1000))
			harness.AssertCost(t, turn.Cost.TurnCost, harness.AvailableCost("0.003", 1))
		})
	}
}

// whichOwnPrice sends one call of model-a by openai with 1,000,000 input tokens, so the amount is the input price.
func (c *costSuite) whichOwnPrice(t *testing.T) {
	price := func(input string, extra ...string) map[string]any {
		body := map[string]any{"model": "model-a", "inputUsd": input, "outputUsd": "10"}
		for i := 0; i+1 < len(extra); i += 2 {
			body[extra[i]] = extra[i+1]
		}
		return body
	}
	for _, row := range []struct {
		name, label string
		prices      []map[string]any
		// applied is the index in prices of the price that the call takes.
		applied int
		amount  string
	}{
		{
			"the price of the provider wins over the price with no provider", "cost-provider",
			[]map[string]any{price("2"), price("3", "provider", "openai")},
			1, "3",
		},
		{
			"the price of another provider is not used", "cost-other-provider",
			[]map[string]any{price("2"), price("3", "provider", "anthropic")},
			0, "2",
		},
		{
			"a price with a future date is not used yet", "cost-future",
			[]map[string]any{price("2"), price("1", "validFrom", harness.ISOText(time.Now().AddDate(50, 0, 0)))},
			0, "2",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			project := c.project(t, row.label)
			var created []harness.ModelPrice
			for _, body := range row.prices {
				created = append(created, c.price(t, project, body))
			}
			harness.SendCostTurn(t, c.s, project, 1, "", chatCall(1, 2, "model-a", harness.TokenUsage(1_000_000, 0)...))

			detail := harness.ReadCostTurn(t, c.s, c.w.A.As(harness.RoleViewer), project, 1)
			harness.AssertCost(t, detail.Cost.TurnCost, harness.AvailableCost(row.amount, 1))
			line := harness.Only(t, detail.Cost.Lines, "lines")
			harness.Equal(t, "applied price", line.Price, projectPrice(created[row.applied]))
		})
	}
}

// noCachePrice: model-b has no cache prices, so its 2,000 input tokens, cache read included, all cost the input price.
func (c *costSuite) noCachePrice(t *testing.T) {
	project := c.project(t, "cost-no-cache-price")
	b := c.price(t, project, map[string]any{"model": "model-b", "inputUsd": "1", "outputUsd": "3"})
	harness.SendCostTurn(t, c.s, project, 1, "", chatCall(1, 2, "model-b", append(harness.TokenUsage(2000, 0), cacheRead(1000))...))

	detail := harness.ReadCostTurn(t, c.s, c.w.A.As(harness.RoleViewer), project, 1)
	harness.AssertCost(t, detail.Cost.TurnCost, harness.AvailableCost("0.002", 1))
	line := harness.Only(t, detail.Cost.Lines, "lines")
	harness.Equal(t, "price, with null cache prices", line.Price, projectPrice(b))
}
