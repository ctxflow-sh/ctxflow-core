package harness

import (
	"slices"
	"testing"
)

// TurnCost is the cost object of a turn or of a conversation. Amount is null when no call has a cost.
type TurnCost struct {
	Status      string   `json:"status"`
	Amount      *string  `json:"amount"`
	Currency    string   `json:"currency"`
	PricedCalls int      `json:"pricedCalls"`
	TotalCalls  int      `json:"totalCalls"`
	Reasons     []string `json:"reasons"`
}

// DetailCost is the cost of the turn detail, which also has the calculation.
type DetailCost struct {
	TurnCost
	Lines []CostLine `json:"lines"`
}

// CostLine is one line of the calculation of a turn.
type CostLine struct {
	Provider         *string    `json:"provider"`
	Model            *string    `json:"model"`
	Calls            int        `json:"calls"`
	TokensIn         *int       `json:"tokensIn"`
	TokensOut        *int       `json:"tokensOut"`
	TokensCacheRead  *int       `json:"tokensCacheRead"`
	TokensCacheWrite *int       `json:"tokensCacheWrite"`
	Amount           *string    `json:"amount"`
	Reason           *string    `json:"reason"`
	Price            *LinePrice `json:"price"`
}

// LinePrice is the price that a line of the calculation applied.
type LinePrice struct {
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

// CostTurn is the part of the turn detail that the cost tests read.
type CostTurn struct {
	Ref             string      `json:"ref"`
	ConversationRef *string     `json:"conversationRef"`
	TokensIn        *int        `json:"tokensIn"`
	Cost            *DetailCost `json:"cost"`
	Conversation    *struct {
		Cost *TurnCost `json:"cost"`
	} `json:"conversation"`
}

// CostConversation is the conversation key of every turn that SendCostTurn sends.
const CostConversation = "cost-chat"

// ChatCall is the span of one LLM call (GenAI) of the turn whose span is 1, at the time at of its turn (empty is the
// default of the harness): the price of a call is the one of its own start. usage holds its token attributes.
func ChatCall(at string, trace, span int, provider, model string, usage ...KeyValue) OTLPSpan {
	attrs := append([]KeyValue{
		Attribute("gen_ai.operation.name", "chat"), Attribute("gen_ai.provider.name", provider),
		Attribute("gen_ai.request.model", model),
	}, usage...)
	return NewSpan(SpanOptions{
		Name: "chat " + model, Trace: trace, Span: span, Parent: 1, At: at, From: 100 * span, To: 100*span + 50,
		Attributes: attrs,
	})
}

// TokenUsage are the input and output token counts of a call (GenAI).
func TokenUsage(in, out int) []KeyValue {
	return []KeyValue{Attribute("gen_ai.usage.input_tokens", in), Attribute("gen_ai.usage.output_tokens", out)}
}

// SendCostTurn ingests one turn of trace in the conversation CostConversation: an agent span with the calls under it.
// at is the start of the turn; empty is the default of the harness.
func SendCostTurn(t testing.TB, s *Server, tenant Tenant, trace int, at string, calls ...OTLPSpan) {
	t.Helper()
	agent := AgentSpan("assistant", SpanOptions{
		Trace: trace, Span: 1, At: at, To: 5000,
		Attributes: []KeyValue{Attribute("gen_ai.conversation.id", CostConversation)},
	})
	IngestOK(t, s, tenant.Secret, RequestBody("cost-app", append([]OTLPSpan{agent}, calls...)...))
}

// ReadCostTurn is the detail of the one turn of the trace, which must have a cost object.
func ReadCostTurn(t testing.TB, s *Server, cred Credential, tenant Tenant, trace int) CostTurn {
	t.Helper()
	turn := Only(t, TraceTurns[CostTurn](t, s, cred, tenant, TraceOf(trace)), "turns of the trace")
	Deref(t, turn.Cost, "cost of the turn")
	return turn
}

// AssertCost compares a cost object without its lines; the order of the reasons is not compared.
func AssertCost(t testing.TB, got, want TurnCost) {
	t.Helper()
	got.Reasons = slices.Clone(got.Reasons)
	slices.Sort(got.Reasons)
	Equal(t, "cost", got, want)
}

// AvailableCost is the cost of calls calls that all have one.
func AvailableCost(amount string, calls int) TurnCost {
	return TurnCost{
		Status: "available", Amount: &amount, Currency: "USD", PricedCalls: calls, TotalCalls: calls, Reasons: []string{},
	}
}
