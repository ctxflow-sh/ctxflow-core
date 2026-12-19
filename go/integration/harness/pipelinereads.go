package harness

import (
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

// API is the path of the environment of the tenant in the API: /api/v1/environments/<id>.
func (tn Tenant) API() string { return "/api/v1/environments/" + tn.EnvironmentID }

// RecentWindow is like Window but ends 60 days from now: the per-day series of the Health read cover the last 90 days.
func RecentWindow() string {
	return "from=1970-01-01T00:00:00Z&to=" + time.Now().AddDate(0, 0, 60).UTC().Format("2006-01-02") + "T00:00:00Z"
}

// IngestSpans posts the spans as one request of the service "svc" with the ingest key of the tenant, requiring 200.
func IngestSpans(t testing.TB, s *Server, tenant Tenant, spans ...OTLPSpan) {
	t.Helper()
	IngestOK(t, s, tenant.Secret, RequestBody("svc", spans...))
}

// KindCount is a number of artifacts of a kind.
type KindCount struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// PipelineRun is a pipeline run as the list gives it (the fields the tests read).
type PipelineRun struct {
	Ref         string   `json:"ref"`
	Name        *string  `json:"name"`
	ParentRef   *string  `json:"parentRef"`
	ParentName  *string  `json:"parentName"`
	Status      string   `json:"status"`
	Open        bool     `json:"open"`
	StepCount   int      `json:"stepCount"`
	TraceCount  int      `json:"traceCount"`
	FailedSteps int      `json:"failedSteps"`
	NotThrough  int      `json:"notThrough"`
	StepNames   []string `json:"stepNames"`
	StartedAt   string   `json:"startedAt"`
	EndedAt     *string  `json:"endedAt"`
}

// Label is the name of the run, or the name of its first step for a run of a trace.
func (r PipelineRun) Label() string {
	if r.Name != nil {
		return *r.Name
	}
	if len(r.StepNames) > 0 {
		return r.StepNames[0]
	}
	return ""
}

// PipelineRunPage is a page of pipeline runs.
type PipelineRunPage struct {
	Instrumented bool          `json:"instrumented"`
	Items        []PipelineRun `json:"items"`
	NextCursor   *string       `json:"nextCursor"`
}

// PipelineRuns reads the runs of the environment in the Window; query (without a leading &) adds parameters.
func PipelineRuns(t testing.TB, s *Server, cred Credential, tenant Tenant, query string) PipelineRunPage {
	t.Helper()
	path := tenant.API() + "/pipelines?" + Window
	if query != "" {
		path += "&" + query
	}
	return OK[PipelineRunPage](t, Get(t, s, cred, path))
}

// RunLabels reads the runs like PipelineRuns and returns their Label, sorted.
func RunLabels(t testing.TB, s *Server, cred Credential, tenant Tenant, query string) []string {
	t.Helper()
	items := PipelineRuns(t, s, cred, tenant, query).Items
	labels := make([]string, len(items))
	for i, r := range items {
		labels[i] = r.Label()
	}
	slices.Sort(labels)
	return labels
}

// RunNamed finds a run of the list by its own name and fails the test when there is none.
func RunNamed(t testing.TB, runs []PipelineRun, name string) PipelineRun {
	t.Helper()
	return Find(t, runs, "run "+name, func(r PipelineRun) bool { return r.Name != nil && *r.Name == name })
}

// RunLabeled finds a run of the list by its Label (a run of a trace has no name) and fails the test when there is none.
func RunLabeled(t testing.TB, runs []PipelineRun, label string) PipelineRun {
	t.Helper()
	return Find(t, runs, "run "+label, func(r PipelineRun) bool { return r.Label() == label })
}

// RunRefd finds a run of the list by its ref and fails the test when there is none.
func RunRefd(t testing.TB, runs []PipelineRun, ref string) PipelineRun {
	t.Helper()
	return Find(t, runs, "run "+ref, func(r PipelineRun) bool { return r.Ref == ref })
}

// OperationView is an operation of a call (the fields the tests read).
type OperationView struct {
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

// NotThroughInput is an input of a failed step that no later step took over.
type NotThroughInput struct {
	Kind         string  `json:"kind"`
	Ref          string  `json:"ref"`
	VersionLabel *string `json:"versionLabel"`
	VersionKey   string  `json:"versionKey"`
}

// RunStep is a step of a run detail.
type RunStep struct {
	Name            string            `json:"name"`
	Attempt         *int              `json:"attempt"`
	Status          string            `json:"status"`
	Superseded      bool              `json:"superseded"`
	SpanID          string            `json:"spanId"`
	ParentSpanRef   *string           `json:"parentSpanRef"`
	Inputs          []KindCount       `json:"inputs"`
	Outputs         []KindCount       `json:"outputs"`
	Discarded       int               `json:"discarded"`
	Calls           []OperationView   `json:"calls"`
	CallsTruncated  bool              `json:"callsTruncated"`
	NotThroughCount int               `json:"notThroughCount"`
	NotThrough      []NotThroughInput `json:"notThrough"`
	Turns           []StepTurn        `json:"turns"`
	Span            SpanLink          `json:"span"`
}

// StepTurn is a turn of an agent that ran inside a step.
type StepTurn struct {
	AgentName *string `json:"agentName"`
	Ref       string  `json:"ref"`
}

// PipelineRunDetail is the detail of a pipeline run.
type PipelineRunDetail struct {
	PipelineRun
	Children []PipelineRun `json:"children"`
	Steps    []RunStep     `json:"steps"`
}

// RunDetailOf reads the detail of the run with the ref.
func RunDetailOf(t testing.TB, s *Server, cred Credential, tenant Tenant, ref string) PipelineRunDetail {
	t.Helper()
	return readByRef[PipelineRunDetail](t, s, cred, tenant, "/pipelines/", ref)
}

// Lineage is the freshness verdict of a retrieved item.
type Lineage struct {
	Confidence         string    `json:"confidence"`
	EvidenceIDs        []int     `json:"evidenceIds"`
	HashOrigin         *string   `json:"hashOrigin"`
	IndexEventIDs      []int     `json:"indexEventIds"`
	SourceEventIDs     []int     `json:"sourceEventIds"`
	Latest             *Latest   `json:"latest"`
	Published          Published `json:"published"`
	SourceReasonCode   string    `json:"sourceReasonCode"`
	SourceState        string    `json:"sourceState"`
	T                  *string   `json:"t"`
	TOrigin            *string   `json:"tOrigin"`
	Validity           string    `json:"validity"`
	ValidityReasonCode string    `json:"validityReasonCode"`
}

// Latest is the newest known state of the source of an item.
type Latest struct {
	Deleted    bool    `json:"deleted"`
	Hash       *string `json:"hash"`
	Level      string  `json:"level"`
	ObservedAt string  `json:"observedAt"`
	Version    *string `json:"version"`
}

// Published is the version of the source in force when the item was read.
type Published struct {
	Hash       *string `json:"hash"`
	Level      *string `json:"level"`
	SourceName *string `json:"sourceName"`
	Version    *string `json:"version"`
}

// ContextItem is an item a tool call returned.
type ContextItem struct {
	Ref     string  `json:"ref"`
	Lineage Lineage `json:"lineage"`
}

// ToolCall is a tool call of a turn.
type ToolCall struct {
	ID           string        `json:"id"`
	SpanRef      string        `json:"spanRef"`
	ToolName     string        `json:"toolName"`
	Access       string        `json:"access"`
	ContextItems []ContextItem `json:"contextItems"`
	Activity     Activity      `json:"activity"`
}

// Activity is what a call did: its operations.
type Activity struct {
	Operations []OperationView `json:"operations"`
}

// StepContext is the step and run a turn ran in.
type StepContext struct {
	RunRef     string  `json:"runRef"`
	RunName    *string `json:"runName"`
	StepName   string  `json:"stepName"`
	StepStatus string  `json:"stepStatus"`
	Attempt    *int    `json:"attempt"`
}

// UnavailableOmission is an omission kind that cannot be judged, with the reason.
type UnavailableOmission struct {
	Kind       string  `json:"kind"`
	Reason     string  `json:"reason"`
	UnlockedBy *string `json:"unlockedBy"`
}

// TurnDetail is the detail of a turn (the fields the tests read).
type TurnDetail struct {
	Ref                  string                `json:"ref"`
	TokensIn             *int                  `json:"tokensIn"`
	TokensOut            *int                  `json:"tokensOut"`
	Step                 *StepContext          `json:"step"`
	ToolCalls            []ToolCall            `json:"toolCalls"`
	OutsideTool          Activity              `json:"outsideTool"`
	UnavailableOmissions []UnavailableOmission `json:"unavailableOmissions"`
}

// TurnOf reads the detail of the turn with the ref.
func TurnOf(t testing.TB, s *Server, cred Credential, tenant Tenant, ref string) TurnDetail {
	t.Helper()
	return readByRef[TurnDetail](t, s, cred, tenant, "/turns/", ref)
}

// OwnerCredential seeds an owner of the tenant and returns their session as a credential.
func OwnerCredential(t testing.TB, tenant Tenant) Credential {
	t.Helper()
	return Credential{Cookie: SeedSession(t, tenant)}
}

// HexHash is a 64-character hash made of the character c: the text hash of a chunk in the scenarios.
func HexHash(c string) string { return strings.Repeat(c, 64) }

// TextOr is the text of an optional field, or none when it is null.
func TextOr(p *string, none string) string {
	if p == nil {
		return none
	}
	return *p
}

// readByRef reads the detail at the collection of the environment with the ref.
func readByRef[T any](t testing.TB, s *Server, cred Credential, tenant Tenant, collection, ref string) T {
	t.Helper()
	return OK[T](t, Get(t, s, cred, tenant.API()+collection+url.PathEscape(ref)))
}
