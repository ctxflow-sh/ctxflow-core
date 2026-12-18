package analytics

import "sort"

// The rows of a page of app calls: a paired MCP call is one row (its server span is merged into the client one), and
// the HTTP calls that run inside it in time are its transport. Reference: listAppCallRows of
// server/analytics/app-calls.repo.ts.

// appCallSpans is what a page of calls reads: the spans of the page and the other spans of their traces.
type appCallSpans struct {
	page    []*DetailSpan
	related []*DetailSpan
}

func operationOf(envID string, s *DetailSpan) *turnOperation {
	row := operationRowOf(envID, s)
	if row == nil {
		return nil
	}
	return &turnOperation{operationRow: *row}
}

func operationsOf(envID string, spans []*DetailSpan, keep func(*DetailSpan) bool) []*turnOperation {
	var out []*turnOperation
	for _, s := range spans {
		if !keep(s) {
			continue
		}
		if op := operationOf(envID, s); op != nil {
			out = append(out, op)
		}
	}
	return out
}

// relatedOf are the spans of the traces of the page that matter to it: the HTTP calls, and the server halves of the
// pairs of the page.
func relatedOf(traces map[string]*DetailTrace, page []*DetailSpan) []*DetailSpan {
	pairs := map[string]bool{}
	seen := map[string]bool{}
	for _, s := range page {
		if s.PairID != nil {
			pairs[s.TraceID+"|"+*s.PairID] = true
		}
	}
	var out []*DetailSpan
	for _, s := range page {
		if seen[s.TraceID] || traces[s.TraceID] == nil {
			continue
		}
		seen[s.TraceID] = true
		spans := traces[s.TraceID].Spans
		for i := range spans {
			x := &spans[i]
			http := x.AppProtocol != nil && *x.AppProtocol == "http"
			server := x.AppSide != nil && *x.AppSide == "server" && x.PairID != nil && pairs[x.TraceID+"|"+*x.PairID]
			if http || server {
				out = append(out, x)
			}
		}
	}
	return out
}

// mcpHostOf is the MCP call whose time contains the HTTP call `t`, the latest started: the call it is the transport of.
func mcpHostOf(views []placedView, t placedView) *placedView {
	var best *placedView
	for i := range views {
		v := &views[i]
		if v.row.protocol != "mcp" || v.row.span.TraceID != t.row.span.TraceID || v.row.startedAt.After(t.row.startedAt) {
			continue
		}
		if v.row.endedAt != nil && (t.row.endedAt == nil || v.row.endedAt.Before(*t.row.endedAt)) {
			continue
		}
		if best == nil || v.row.startedAt.After(best.row.startedAt) {
			best = v
		}
	}
	return best
}

// appCallRowsOf is the rows of the page in its order, with the transport folded under the MCP calls.
func appCallRowsOf(envID string, in appCallSpans) []AppCallRow {
	inPage := map[int64]bool{}
	order := map[int64]int{}
	for i, s := range in.page {
		inPage[s.ID] = true
		order[s.ID] = i
	}
	notPage := func(s *DetailSpan) bool { return !inPage[s.ID] }
	rows := operationsOf(envID, in.page, func(*DetailSpan) bool { return true })
	rows = append(rows, operationsOf(envID, in.related, func(s *DetailSpan) bool {
		return notPage(s) && s.AppSide != nil && *s.AppSide == "server" && s.PairID != nil
	})...)
	views := operationViews(rows)
	transport := operationViews(operationsOf(envID, in.related, func(s *DetailSpan) bool {
		return notPage(s) && s.AppProtocol != nil && *s.AppProtocol == "http"
	}))
	for _, t := range transport {
		if host := mcpHostOf(views, t); host != nil {
			host.node.transport = append(host.node.transport, t.node)
		}
	}
	var placed []placedView
	for _, v := range views {
		if inPage[v.row.span.ID] {
			placed = append(placed, v)
		}
	}
	sort.SliceStable(placed, func(i, j int) bool { return order[placed[i].row.span.ID] < order[placed[j].row.span.ID] })
	out := make([]AppCallRow, len(placed))
	for i, v := range placed {
		out[i] = AppCallRow{OperationView: v.node.done(), ServiceName: v.row.span.ServiceName, TraceID: v.row.span.TraceID}
	}
	return out
}
