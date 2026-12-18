package analytics

import "github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"

// The bodies of the omissions and tool stats responses.

// OmissionKindSummaryBody is the count of one kind in the summary.
type OmissionKindSummaryBody struct {
	Kind          string  `json:"kind" enum:"no_retrieval,tool_failed,retrieval_failed,stale_context"`
	Label         string  `json:"label"`
	Definition    string  `json:"definition"`
	Status        string  `json:"status" enum:"available,unavailable"`
	Count         *int    `json:"count" nullable:"true" doc:"Omissions of this kind in the slice; null when unavailable."`
	Reason        *string `json:"reason" nullable:"true" doc:"Why the kind is unavailable; null otherwise."`
	UnlockedBy    *string `json:"unlockedBy" nullable:"true" doc:"The integration that unlocks the kind; null when available or when none helps."`
	PartialReason *string `json:"partialReason" nullable:"true" doc:"Set when count is an undercount (a read cap cut the evaluation): why. Null when exact."`
}

// OmissionRangeBody is the range of a summary as the caller sent it.
type OmissionRangeBody struct {
	From string `json:"from" format:"date-time"`
	To   string `json:"to" format:"date-time"`
}

// OmissionSummaryBody is the response of the omissions per kind.
type OmissionSummaryBody struct {
	EnvironmentID string                    `json:"environmentId"`
	Range         OmissionRangeBody         `json:"range"`
	AgentID       *string                   `json:"agentId" nullable:"true" doc:"The agent filter as given (the agent's id); null when none."`
	Kinds         []OmissionKindSummaryBody `json:"kinds"`
}

func omissionSummaryBody(s OmissionSummary) OmissionSummaryBody {
	out := OmissionSummaryBody{
		EnvironmentID: s.EnvironmentID, Range: OmissionRangeBody{From: s.From, To: s.To}, AgentID: s.AgentID,
		Kinds: slicesx.Map(s.Kinds, func(k OmissionKindSummary) OmissionKindSummaryBody { return OmissionKindSummaryBody(k) }),
	}
	return out
}

// OmissionPageBody is a page of omissions, newest first.
type OmissionPageBody struct {
	Items       []OmissionBody            `json:"items"`
	NextCursor  *string                   `json:"nextCursor" nullable:"true" minLength:"1"`
	Unavailable []UnavailableOmissionKind `json:"unavailable" doc:"Kinds left out because their signals are missing in the environment."`
}

func omissionPageBody(p OmissionPage) OmissionPageBody {
	out := OmissionPageBody{Items: make([]OmissionBody, len(p.Items)), NextCursor: p.NextCursor, Unavailable: p.Unavailable}
	for i, o := range p.Items {
		out.Items[i] = omissionBodyOf(o)
	}
	return out
}

// ToolTargetBody is an endpoint or table a tool reached.
type ToolTargetBody struct {
	Protocol        string  `json:"protocol" enum:"http,db,mcp"`
	Method          *string `json:"method" nullable:"true" doc:"HTTP method, database operation or MCP method."`
	Host            *string `json:"host" nullable:"true" doc:"HTTP host or MCP server (its name); null for a database."`
	System          *string `json:"system" nullable:"true" doc:"Database system."`
	Target          *string `json:"target" nullable:"true" doc:"Route template (or the table, or the MCP resource); null when the call named none."`
	TemplateDerived bool    `json:"templateDerived"`
	Calls           int     `json:"calls"`
	Access          string  `json:"access" enum:"read,write,unknown" doc:"write if any call of the line wrote, else read if all read, else unknown."`
}

// ToolDurationBody is the median and the 95th percentile of the duration of the calls, in milliseconds.
type ToolDurationBody struct {
	MedianMs *int64 `json:"medianMs" nullable:"true"`
	P95Ms    *int64 `json:"p95Ms" nullable:"true"`
}

// ToolStatBody is the calls of one tool in the window.
type ToolStatBody struct {
	ToolName    string           `json:"toolName" doc:"The tool name as stored: unknown is the tool without a name."`
	Calls       int              `json:"calls"`
	Failures    int              `json:"failures"`
	Reads       int              `json:"reads"`
	Writes      int              `json:"writes"`
	Unknown     int              `json:"unknown"`
	Duration    ToolDurationBody `json:"duration"`
	Targets     []ToolTargetBody `json:"targets" doc:"Destinations the tool's operations reached; model transport is left out."`
	TargetCount int              `json:"targetCount" doc:"All distinct destinations; more than targets holds when the list was cut."`
}

// ToolStatsPageBody is the per-tool view of a window.
type ToolStatsPageBody struct {
	Window      AppliedWindow  `json:"window"`
	Items       []ToolStatBody `json:"items"`
	ToolCount   int            `json:"toolCount" doc:"Distinct tools in the window; more than items holds when the list was cut."`
	NextOffset  *int           `json:"nextOffset" nullable:"true" doc:"offset of the next page of tools; null on the last one."`
	Unavailable *string        `json:"unavailable" nullable:"true" doc:"Why the actions cannot be computed (tool calls not received); then no figure is a 0."`
}

func toolStatsPageBody(p ToolStatsPage) ToolStatsPageBody {
	out := ToolStatsPageBody{
		Window: p.Window, Items: make([]ToolStatBody, len(p.Items)), ToolCount: p.ToolCount, NextOffset: p.NextOffset, Unavailable: p.Unavailable,
	}
	for i, t := range p.Items {
		item := ToolStatBody{
			ToolName: t.ToolName, Calls: t.Calls, Failures: t.Failures, Reads: t.Reads, Writes: t.Writes, Unknown: t.Unknown,
			Duration: ToolDurationBody(t.Duration), Targets: slicesx.Map(t.Targets, func(g ToolTarget) ToolTargetBody { return ToolTargetBody(g) }), TargetCount: t.TargetCount,
		}
		out.Items[i] = item
	}
	return out
}
