package harness

import (
	"encoding/json"
	"testing"
)

// Optional is a JSON field that is missing, null or a value: a pointer cannot tell the first two apart.
type Optional[T any] struct {
	// Present is true when the key is in the object, whatever its value.
	Present bool
	// Value is nil when the field is missing or null.
	Value *T
}

// UnmarshalJSON records that the key is present, then reads its value (null leaves Value nil).
func (o *Optional[T]) UnmarshalJSON(data []byte) error {
	o.Present = true
	return json.Unmarshal(data, &o.Value)
}

// IsNull is true when the key is present and its value is null.
func (o Optional[T]) IsNull() bool { return o.Present && o.Value == nil }

// TurnDetail is the part of a turn of GET /environments/{id}/turns/{ref} that the tests read.
type TurnDetail struct {
	Ref  string `json:"ref"`
	Span struct {
		SpanRef string `json:"spanRef"`
	} `json:"span"`
	Status    *string `json:"status"`
	TokensIn  *int    `json:"tokensIn"`
	TokensOut *int    `json:"tokensOut"`
	// Step is null for a turn that runs in no step.
	Step Optional[StepContext] `json:"step"`
	// Conversation is null for a turn that belongs to none.
	Conversation Optional[struct{}] `json:"conversation"`
	// Agent is null for a turn that no span names.
	Agent *struct {
		Name *string `json:"name"`
	} `json:"agent"`
	ToolCalls            []ToolCall            `json:"toolCalls"`
	OutsideTool          Activity              `json:"outsideTool"`
	UnavailableOmissions []UnavailableOmission `json:"unavailableOmissions"`
}

// StepContext is the step and run a turn ran in.
type StepContext struct {
	RunRef     string  `json:"runRef"`
	RunName    *string `json:"runName"`
	StepName   string  `json:"stepName"`
	StepStatus string  `json:"stepStatus"`
	Attempt    *int    `json:"attempt"`
}

// ToolCall is a row of the tool calls of a turn: a client or a server row of one call.
type ToolCall struct {
	ID           string        `json:"id"`
	PairID       string        `json:"pairId"`
	CallKey      string        `json:"callKey"`
	Kind         string        `json:"kind"`
	ToolName     string        `json:"toolName"`
	Side         string        `json:"side"`
	Status       string        `json:"status"`
	Tool         bool          `json:"tool"`
	SpanRef      string        `json:"spanRef"`
	Access       string        `json:"access"`
	ContextItems []ContextItem `json:"contextItems"`
	Activity     Activity      `json:"activity"`
}

// ContextItem is an item a tool call delivered: its ref and rank, and the lineage of its source.
type ContextItem struct {
	Ref     string  `json:"ref"`
	Rank    int     `json:"rank"`
	Lineage Lineage `json:"lineage"`
}

// Activity is what a call did: its operations.
type Activity struct {
	Operations []Operation `json:"operations"`
}

// Operation is an operation of a call (the fields the tests read).
type Operation struct {
	Protocol        string   `json:"protocol"`
	Method          string   `json:"method"`
	System          *string  `json:"system"`
	Target          *string  `json:"target"`
	TargetTemplate  *string  `json:"targetTemplate"`
	TemplateDerived bool     `json:"templateDerived"`
	Host            *string  `json:"host"`
	ServerName      *string  `json:"serverName"`
	StatusCode      *int     `json:"statusCode"`
	Status          *string  `json:"status"`
	Access          string   `json:"access"`
	AccessBasis     string   `json:"accessBasis"`
	DurationMs      *float64 `json:"durationMs"`
	Sides           []string `json:"sides"`
	Span            SpanLink `json:"span"`
}

// SpanLink is the ref of a span and of its trace.
type SpanLink struct {
	SpanRef  string `json:"spanRef"`
	TraceRef string `json:"traceRef"`
}

// TraceTurns reads the turns of a trace as the API shows them: the links of the trace detail, then each turn, decoded
// into a T (a TurnDetail, or a generic value to compare two reads).
func TraceTurns[T any](t testing.TB, s *Server, cred Credential, tenant Tenant, traceID string) []T {
	t.Helper()
	env := "/api/v1/environments/" + tenant.EnvironmentID
	detail := GetJSON[struct {
		Links struct {
			Turns []struct{ Ref string } `json:"turns"`
		} `json:"links"`
	}](t, s, cred, env+"/traces/"+StableRef(tenant.EnvironmentID, traceID))
	turns := make([]T, len(detail.Links.Turns))
	for i, link := range detail.Links.Turns {
		turns[i] = GetJSON[T](t, s, cred, env+"/turns/"+link.Ref)
	}
	return turns
}

// Turn is the one turn of the ingested trace, as the API shows it; the test fails when the trace has not exactly one.
func (r IngestedTrace) Turn(t testing.TB, s *Server) TurnDetail {
	t.Helper()
	turns := TraceTurns[TurnDetail](t, s, Credential{Cookie: r.Cookie}, r.Tenant, r.TraceID)
	if len(turns) != 1 {
		t.Fatalf("trace %s has %d turns, want 1", r.TraceID, len(turns))
	}
	return turns[0]
}
