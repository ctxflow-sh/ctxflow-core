package analytics

import (
	"strings"
)

// The actions readers: the tool calls of an environment, per end user, per tool and per destination.
// One action is one logical call: the client and the server row of a call count once.

const (
	// topTools is the tools listed in the summary of the users page.
	topTools = 10

	// The head rows of a call page of one agent: the newest activity rows of step one, the first and the largest batch of
	// step two.
	agentTopRows      = 2000
	agentFirstBatch   = 500
	agentMaxBatch     = 32000
	userAgentMaxBatch = 500

	// The head rows a user scope reads per round: the first, the largest, and the budget of one request.
	userHeadsFirst  = 100
	userHeadsMax    = 3200
	userHeadsBudget = 5000

	// identityNote says that identity can come from a conversation id alone.
	identityNote = " (Identity can come from session.id / gen_ai.conversation.id alone; the per-user breakdown also needs user.id)"
)

// actionsUnavailable is why the actions cannot be computed (tool calls not received; the per-user views also need
// identity); nil when they can.
func actionsUnavailable(present map[Signal]bool, byUser bool) *string {
	requires := []Signal{SignalTools}
	if byUser {
		requires = []Signal{SignalIdentity, SignalTools}
	}
	w := unavailableWithout(requires, present)
	if w == nil {
		return nil
	}
	reason := w.reason
	if byUser && !present[SignalIdentity] {
		reason += identityNote
	}
	return &reason
}

// ToolTargetsPage is a page of the destinations of one tool.
type ToolTargetsPage struct {
	Window      AppliedWindow
	Items       []ToolTarget
	TargetCount int
	NextOffset  *int
}

// toolTargetsPageOf is the page of destinations the statement returned for the offset and the limit asked.
func toolTargetsPageOf(window AppliedWindow, offset, limit int, rows []targetRow) ToolTargetsPage {
	out := ToolTargetsPage{Window: window, Items: make([]ToolTarget, len(rows))}
	for i, r := range rows {
		out.Items[i] = toolTargetOf(r)
	}
	if len(rows) > 0 {
		out.TargetCount = rows[0].TargetCount
	}
	if next := offset + limit; next < out.TargetCount {
		out.NextOffset = &next
	}
	return out
}

// ActionTotals is the calls of a user, or of the unattributed bucket, in the slice.
type ActionTotals struct {
	Calls       int
	Failures    int
	RemoteCalls int
	LocalCalls  int
	LastCallAt  *string
}

// totalsRow is a group of calls as the statement returns it.
type totalsRow struct {
	Calls       int     `json:"calls"`
	Failures    int     `json:"failures"`
	RemoteCalls int     `json:"remoteCalls"`
	LastCallAt  *string `json:"lastCallAt"`
}

func (r totalsRow) totals() ActionTotals {
	return ActionTotals{Calls: r.Calls, Failures: r.Failures, RemoteCalls: r.RemoteCalls, LocalCalls: r.Calls - r.RemoteCalls, LastCallAt: r.LastCallAt}
}

// userTotalsRow is the totals of one user.
type userTotalsRow struct {
	totalsRow
	UserRef string `json:"userRef"`
}

// allTotalsRow is the totals of the whole slice and its distinct users.
type allTotalsRow struct {
	totalsRow
	Users int `json:"users"`
}

// toolCountRow is the calls and failures of one tool.
type toolCountRow struct {
	ToolName string `json:"toolName"`
	Calls    int    `json:"calls"`
	Failures int    `json:"failures"`
}

// UserActions is the totals of one end user.
type UserActions struct {
	UserRef string
	ActionTotals
}

// ActionsSummary is the whole-slice figures above the per-user list.
type ActionsSummary struct {
	Totals ActionTotals
	Users  int
	ByTool []toolCountRow
}

// ActionUsersPage is a page of users by calls, most first.
type ActionUsersPage struct {
	Items        []UserActions
	NextCursor   *string
	Summary      *ActionsSummary
	Unattributed *ActionTotals
	Unavailable  *string
}

// usersCursor is the position of a page of users: the calls and the user of the last row and the latest arrival of the
// first page.
type usersCursor struct {
	Calls int
	User  string
	AsOf  int64
}

// parseUsersCursor decodes `[calls, user, asOfMs]`; ok is false on anything else.
func parseUsersCursor(cursor string) (usersCursor, bool) {
	parts := decodeCursor(cursor)
	if len(parts) < 3 {
		return usersCursor{}, false
	}
	calls, callsOK := safeInt(parts[0])
	user, userOK := parts[1].(string)
	asOf, asOfOK := safeInt(parts[2])
	if !callsOK || !userOK || !asOfOK {
		return usersCursor{}, false
	}
	return usersCursor{Calls: int(calls), User: user, AsOf: asOf}, true
}

// usersPageOf is the page of users the statement returned: one row past the limit says there is a next page.
func usersPageOf(rows []userTotalsRow, limit int, asOf int64, unattributed totalsRow, all *allTotalsRow, byTool []toolCountRow) ActionUsersPage {
	page := rows
	if len(page) > limit {
		page = page[:limit]
	}
	out := ActionUsersPage{Items: make([]UserActions, len(page))}
	for i, r := range page {
		out.Items[i] = UserActions{UserRef: r.UserRef, ActionTotals: r.totals()}
	}
	if len(rows) > limit {
		last := page[len(page)-1]
		out.NextCursor = new(encodeCursor(last.Calls, last.UserRef, asOf))
	}
	u := unattributed.totals()
	out.Unattributed = &u
	if all != nil {
		out.Summary = &ActionsSummary{Totals: all.totals(), Users: all.Users, ByTool: byTool}
	}
	return out
}

// ActionCall is one logical tool call.
type ActionCall struct {
	ID                string
	LedgerSeq         int64 // ledger seq of the head row of the call
	TraceRef          string
	ToolName          string
	Status            *string
	Remote            bool
	Sides             []string
	UserRef           *string
	AgentID           *string
	ConversationRef   *string
	ConversationKey   *string
	ConversationTitle *string
	TurnRef           *string
	OccurredAt        string
	Access            *string
	DurationMs        *int64
}

// ActionCallPage is a page of calls, newest first.
type ActionCallPage struct {
	Items       []ActionCall
	NextCursor  *string
	Unavailable *string
}

// actionCallRow is a logical call as the statement returns it.
type actionCallRow struct {
	TraceID       string   `json:"trace_id"`
	SpanRef       string   `json:"span_ref"`
	SpanIDs       []string `json:"span_ids"`
	TraceRef      string   `json:"trace_ref"`
	StartedAtText *string  `json:"started_at_text"`
	ToolName      string   `json:"tool_name"`
	Sides         string   `json:"sides"`
	Remote        bool     `json:"remote"`
	Status        *string  `json:"status"`
	DurationMs    *float64 `json:"duration_ms"`
	Access        *string  `json:"access"`
	UserRef       *string  `json:"user_ref"`
}

// actionCallUserRow is the user of one logical call, by the span ids of its rows.
type actionCallUserRow struct {
	TraceID string   `json:"trace_id"`
	SpanIDs []string `json:"span_ids"`
	UserRef *string  `json:"user_ref"`
}

// headRow is the head row of a call: the row a page is taken from.
type headRow struct {
	TraceID    string
	SpanID     string
	SpanRef    string
	Seq        int64
	ReceivedAt string
}

// keyset is a position of the calls list: after the row `(time, ref)` in page order (ref "" is the end of a scanned
// range: every row strictly older than the time).
type keyset struct {
	Time string
	Ref  string
}

// parseCallsCursor decodes `[time, ref]`; ok is false on anything else.
func parseCallsCursor(cursor string) (keyset, bool) {
	parts := decodeCursor(cursor)
	if len(parts) < 2 {
		return keyset{}, false
	}
	t, timeOK := parts[0].(string)
	ref, refOK := parts[1].(string)
	if !timeOK || !refOK || !validCursorTime(t) {
		return keyset{}, false
	}
	return keyset{Time: t, Ref: ref}, true
}

// accessOf narrows an access as stored.
func accessOf(access string) string {
	switch access {
	case "read", "write", "unknown":
		return access
	}
	return "unknown"
}

// sidesOf is the sides of a call, `client` and `server` as stored.
func sidesOf(sides string) []string {
	out := []string{}
	for s := range strings.SplitSeq(sides, ",") {
		if s == "client" || s == "server" {
			out = append(out, s)
		}
	}
	return out
}
