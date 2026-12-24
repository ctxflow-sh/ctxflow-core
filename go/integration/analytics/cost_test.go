//go:build integration

package analytics

import (
	"net/http"
	"slices"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The expected amounts are written by hand: tokens × USD per 1M tokens, with the cache tokens taken out of the input.

// turnCost is the cost of a turn as every read gives it. Amount is null when no call has a cost.
type turnCost struct {
	Status      string   `json:"status"`
	Amount      *string  `json:"amount"`
	Currency    string   `json:"currency"`
	PricedCalls int      `json:"pricedCalls"`
	TotalCalls  int      `json:"totalCalls"`
	Reasons     []string `json:"reasons"`
}

// detailCost is the cost of the turn detail, which also has the calculation.
type detailCost struct {
	turnCost
	Lines []costLine `json:"lines"`
}

type costLine struct {
	Provider         *string    `json:"provider"`
	Model            *string    `json:"model"`
	Calls            int        `json:"calls"`
	TokensIn         *int       `json:"tokensIn"`
	TokensOut        *int       `json:"tokensOut"`
	TokensCacheRead  *int       `json:"tokensCacheRead"`
	TokensCacheWrite *int       `json:"tokensCacheWrite"`
	Amount           *string    `json:"amount"`
	Reason           *string    `json:"reason"`
	Price            *linePrice `json:"price"`
}

type linePrice struct {
	Source           string  `json:"source"`
	ID               *string `json:"id"`
	Provider         *string `json:"provider"`
	ValidFrom        *string `json:"validFrom"`
	InputUsd         string  `json:"inputUsd"`
	OutputUsd        string  `json:"outputUsd"`
	CacheReadUsd     *string `json:"cacheReadUsd"`
	CacheWriteUsd    *string `json:"cacheWriteUsd"`
	AboveInputTokens *int    `json:"aboveInputTokens"`
	CheckedAt        *string `json:"checkedAt"`
}

type costTurn struct {
	Ref             string      `json:"ref"`
	ConversationRef *string     `json:"conversationRef"`
	TokensIn        *int        `json:"tokensIn"`
	Cost            *detailCost `json:"cost"`
}

type costSuite struct {
	s *harness.Server
	w *harness.World
}

func TestTurnCost(t *testing.T) {
	t.Parallel()
	s := harness.StartServer(t)
	c := &costSuite{s: s, w: harness.SeedWorld(t, s)}
	t.Run("two models and cache give the exact amount, the same in every read", c.exactAmount)
	t.Run("a later price does not change the cost of an earlier turn", c.priceHistory)
	t.Run("a turn with calls that have no cost is partial", c.partial)
	t.Run("a turn with no priced call is unavailable, never zero", c.unavailable)
	t.Run("a framework span and a provider span of one call are charged once", c.chargedOnce)
	t.Run("the own price that applies is chosen by provider and date", c.whichOwnPrice)
	t.Run("a price with no cache price charges those tokens as input", c.noCachePrice)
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

// chatCall is the span of one LLM call (GenAI) of the turn whose span is 1; usage holds its token attributes.
func chatCall(trace, span int, model string, usage ...harness.KeyValue) harness.OTLPSpan {
	return chatCallAt("", trace, span, model, usage...)
}

// chatCallAt is chatCall for a turn that starts at at: the price of a call is the one of its own start.
func chatCallAt(at string, trace, span int, model string, usage ...harness.KeyValue) harness.OTLPSpan {
	attrs := append([]harness.KeyValue{
		harness.Attribute("gen_ai.operation.name", "chat"), harness.Attribute("gen_ai.provider.name", "openai"),
		harness.Attribute("gen_ai.request.model", model),
	}, usage...)
	return harness.NewSpan(harness.SpanOptions{
		Name: "chat " + model, Trace: trace, Span: span, Parent: 1, At: at, From: 100 * span, To: 100*span + 50, Attributes: attrs,
	})
}

func tokens(in, out int) []harness.KeyValue {
	return []harness.KeyValue{
		harness.Attribute("gen_ai.usage.input_tokens", in), harness.Attribute("gen_ai.usage.output_tokens", out),
	}
}

func cacheRead(n int) harness.KeyValue {
	return harness.Attribute("gen_ai.usage.cache_read.input_tokens", n)
}

func cacheWrite(n int) harness.KeyValue {
	return harness.Attribute("gen_ai.usage.cache_creation.input_tokens", n)
}

// send ingests one turn of trace: an agent span with the calls under it. at is the start of the turn; empty is the
// default of the harness.
func (c *costSuite) send(t *testing.T, project harness.Tenant, trace int, at string, calls ...harness.OTLPSpan) {
	t.Helper()
	agent := harness.AgentSpan("assistant", harness.SpanOptions{
		Trace: trace, Span: 1, At: at, To: 5000,
		Attributes: []harness.KeyValue{harness.Attribute("gen_ai.conversation.id", "cost-chat")},
	})
	harness.IngestOK(t, c.s, project.Secret, harness.RequestBody("cost-app", append([]harness.OTLPSpan{agent}, calls...)...))
}

// read is the detail of the one turn of the trace, which must have a cost object.
func (c *costSuite) read(t *testing.T, project harness.Tenant, trace int) costTurn {
	t.Helper()
	turns := harness.TraceTurns[costTurn](t, c.s, c.w.A.As(harness.RoleViewer), project, harness.TraceOf(trace))
	turn := harness.Only(t, turns, "turns of the trace")
	harness.Deref(t, turn.Cost, "cost of the turn")
	return turn
}

// assertCost compares the cost object without its lines; the order of the reasons is not compared.
func assertCost(t *testing.T, got, want turnCost) {
	t.Helper()
	got.Reasons = slices.Clone(got.Reasons)
	slices.Sort(got.Reasons)
	harness.Equal(t, "cost", got, want)
}

func available(amount string, calls int) turnCost {
	return turnCost{
		Status: "available", Amount: &amount, Currency: "USD", PricedCalls: calls, TotalCalls: calls, Reasons: []string{},
	}
}

func projectPrice(p harness.ModelPrice) *linePrice {
	return &linePrice{
		Source: "project_price", ID: &p.ID, Provider: p.Provider, ValidFrom: p.ValidFrom, InputUsd: p.InputUsd, OutputUsd: p.OutputUsd,
		CacheReadUsd: p.CacheReadUsd, CacheWriteUsd: p.CacheWriteUsd,
	}
}

func (c *costSuite) exactAmount(t *testing.T) {
	project := c.project(t, "cost-exact")
	a := modelAPrice(t, c, project)
	b := c.price(t, project, map[string]any{"model": "model-b", "inputUsd": "1", "outputUsd": "3"})
	c.send(t, project, 1, "",
		chatCall(1, 2, "model-a", append(tokens(10000, 500), cacheRead(6000), cacheWrite(1000))...),
		chatCall(1, 3, "model-b", tokens(2000, 100)...))

	detail := c.read(t, project, 1)
	// model-a: 3000×2 + 6000×0.5 + 1000×4 + 500×10 = 0.018; model-b: 2000×1 + 100×3 = 0.0023
	want := available("0.0203", 2)
	assertCost(t, detail.Cost.turnCost, want)
	harness.Equal(t, "lines, by amount from high to low", detail.Cost.Lines, []costLine{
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
func (c *costSuite) sameInOtherReads(t *testing.T, project harness.Tenant, detail costTurn, want turnCost) {
	t.Helper()
	viewer := c.w.A.As(harness.RoleViewer)
	conversation := harness.Deref(t, detail.ConversationRef, "conversationRef")

	list := harness.OK[harness.Page[struct {
		Ref  string    `json:"ref"`
		Cost *turnCost `json:"cost"`
	}]](t, harness.Get(t, c.s, viewer, project.API()+"/conversations/"+conversation+"/turns"))
	listed := harness.Only(t, list.Items, "turns of the conversation")
	harness.Equal(t, "turn of the list", listed.Ref, detail.Ref)
	assertCost(t, harness.Deref(t, listed.Cost, "cost in the turn list"), want)

	chat := harness.OK[struct {
		Turns []struct {
			TurnRef string    `json:"turnRef"`
			Cost    *turnCost `json:"cost"`
		} `json:"turns"`
	}](t, harness.Get(t, c.s, viewer, project.API()+"/chat?conversationRef="+conversation))
	shown := harness.Only(t, chat.Turns, "turns of the chat")
	harness.Equal(t, "turn of the chat", shown.TurnRef, detail.Ref)
	assertCost(t, harness.Deref(t, shown.Cost, "cost in Chat"), want)

	key := c.w.A.ServiceKeys[harness.RoleViewer]
	tool := harness.ToolJSON[costTurn](t, harness.CallTool(t, c.s, key.Secret, "getTurn",
		map[string]string{"environmentId": project.EnvironmentID, "turnRef": detail.Ref}))
	harness.Equal(t, "cost of the MCP tool getTurn", tool.Cost, detail.Cost)
}

func (c *costSuite) priceHistory(t *testing.T) {
	project := c.project(t, "cost-history")
	c.price(t, project, map[string]any{"model": "model-a", "inputUsd": "2", "outputUsd": "10"})
	later := c.price(t, project, map[string]any{
		"model": "model-a", "inputUsd": "1", "outputUsd": "10", "validFrom": "2026-06-01T00:00:00Z",
	})
	c.send(t, project, 1, "2026-05-31T12:00:00Z", chatCallAt("2026-05-31T12:00:00Z", 1, 2, "model-a", tokens(1_000_000, 0)...))
	c.send(t, project, 2, "2026-06-01T12:00:00Z", chatCallAt("2026-06-01T12:00:00Z", 2, 2, "model-a", tokens(1_000_000, 0)...))

	assertCost(t, c.read(t, project, 1).Cost.turnCost, available("2", 1))
	assertCost(t, c.read(t, project, 2).Cost.turnCost, available("1", 1))

	harness.API(t, c.s, c.w.A.As(harness.RoleOwner), http.MethodDelete,
		harness.ModelPricesPath(project.ProjectID)+"/"+later.ID, nil).RequireStatus(t, http.StatusNoContent)

	assertCost(t, c.read(t, project, 1).Cost.turnCost, available("2", 1))
	assertCost(t, c.read(t, project, 2).Cost.turnCost, available("2", 1))
}

func (c *costSuite) partial(t *testing.T) {
	project := c.project(t, "cost-partial")
	modelAPrice(t, c, project)
	c.send(t, project, 1, "",
		chatCall(1, 2, "model-a", tokens(1000, 100)...),
		chatCall(1, 3, "model-x", tokens(1000, 100)...),
		chatCall(1, 4, "model-a"))

	// 1000×2 + 100×10 = 0.003
	assertCost(t, c.read(t, project, 1).Cost.turnCost, turnCost{
		Status: "partial", Amount: new("0.003"), Currency: "USD", PricedCalls: 1, TotalCalls: 3,
		Reasons: []string{"no_price", "no_tokens"},
	})
}

func (c *costSuite) unavailable(t *testing.T) {
	project := c.project(t, "cost-unavailable")
	modelAPrice(t, c, project)
	c.send(t, project, 1, "", chatCall(1, 2, "model-x", tokens(1000, 100)...))
	c.send(t, project, 2, "", chatCall(2, 2, "model-a",
		harness.Attribute("gen_ai.usage.input_tokens", 100), cacheRead(500)))

	for trace, reason := range map[int]string{1: "no_price", 2: "inconsistent_tokens"} {
		assertCost(t, c.read(t, project, trace).Cost.turnCost, turnCost{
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
	provider := harness.NewSpan(harness.SpanOptions{
		Name: "chat model-a", Trace: 1, Span: 3, Parent: 2, From: 200, To: 800,
		Attributes: append([]harness.KeyValue{
			harness.Attribute("gen_ai.operation.name", "chat"), harness.Attribute("gen_ai.provider.name", "openai"),
			harness.Attribute("gen_ai.request.model", "model-a"),
		}, tokens(1000, 100)...),
	})
	c.send(t, project, 1, "", framework, provider)

	turn := c.read(t, project, 1)
	harness.Equal(t, "tokens in of the turn", turn.TokensIn, new(1000))
	assertCost(t, turn.Cost.turnCost, available("0.003", 1))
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
			[]map[string]any{price("2"), price("1", "validFrom", "2099-01-01T00:00:00Z")},
			0, "2",
		},
	} {
		t.Run(row.name, func(t *testing.T) {
			project := c.project(t, row.label)
			var created []harness.ModelPrice
			for _, body := range row.prices {
				created = append(created, c.price(t, project, body))
			}
			c.send(t, project, 1, "", chatCall(1, 2, "model-a", tokens(1_000_000, 0)...))

			detail := c.read(t, project, 1)
			assertCost(t, detail.Cost.turnCost, available(row.amount, 1))
			line := harness.Only(t, detail.Cost.Lines, "lines")
			harness.Equal(t, "applied price", line.Price, projectPrice(created[row.applied]))
		})
	}
}

// noCachePrice: model-b has no cache prices, so its 2,000 input tokens, cache read included, all cost the input price.
func (c *costSuite) noCachePrice(t *testing.T) {
	project := c.project(t, "cost-no-cache-price")
	b := c.price(t, project, map[string]any{"model": "model-b", "inputUsd": "1", "outputUsd": "3"})
	c.send(t, project, 1, "", chatCall(1, 2, "model-b", append(tokens(2000, 0), cacheRead(1000))...))

	detail := c.read(t, project, 1)
	assertCost(t, detail.Cost.turnCost, available("0.002", 1))
	line := harness.Only(t, detail.Cost.Lines, "lines")
	harness.Equal(t, "price, with null cache prices", line.Price, projectPrice(b))
}
