package analytics

import (
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
)

// Call pairing ------------------------------------------------------------------------------------------------------

// pairRowsOf is the pairing rows of the tool spans, with their times in the unit of timeOf.
func pairRowsOf(calls []*DetailSpan, timeOf func(*time.Time) *int64) []pairRow {
	return slicesx.Map(calls, func(c *DetailSpan) pairRow {
		return pairRow{
			SpanID: c.SpanID, ParentSpanID: c.ParentSpanID, Name: callNameOf(c), Side: callSide(c), PairID: c.PairID,
			Started: timeOf(c.StartedAt), Ended: timeOf(c.EndedAt),
		}
	})
}

// pairRow is a tool row as the pairing rule sees it. Times are epoch values in one unit per call: microseconds or milliseconds, as the caller reads them.
type pairRow struct {
	SpanID       string
	ParentSpanID *string
	Name         string
	Side         string
	PairID       *string
	Started      *int64
	Ended        *int64
}

func isParentOf(c, s pairRow) bool { return s.ParentSpanID != nil && c.SpanID == *s.ParentSpanID }

// containsServer is whether the client row c is a candidate twin of the server row s (same name, contains it in time).
func containsServer(c, s pairRow) bool {
	if c.Name != s.Name || c.SpanID == s.SpanID {
		return false
	}
	if c.Started == nil || c.Ended == nil || s.Started == nil || s.Ended == nil {
		return false
	}
	return *c.Started <= *s.Started && *c.Ended >= *s.Ended
}

// closerThan is whether the candidate c starts later than best (the tighter twin), ties by the smaller span id.
func closerThan(c pairRow, best *pairRow) bool {
	if best == nil {
		return true
	}
	if *c.Started == *best.Started {
		return c.SpanID < best.SpanID
	}
	return *c.Started > *best.Started
}

// transportHosts is the client transport rows, each with the span id of the client row it is part of.
func transportHosts(rows []pairRow) map[string]string {
	var clients []pairRow
	for _, r := range rows {
		if r.Side == "client" {
			clients = append(clients, r)
		}
	}
	out := map[string]string{}
	for _, t := range clients {
		if t.Name != unnamedTool {
			continue
		}
		for _, c := range clients {
			if isParentOf(c, t) {
				out[t.SpanID] = c.SpanID
				break
			}
		}
	}
	return out
}

// twinOf is the client row a server row with no pair id joins: its parent, else the tightest same-name row that
// contains it.
func twinOf(s pairRow, clients []pairRow) *pairRow {
	for i := range clients {
		if isParentOf(clients[i], s) {
			return &clients[i]
		}
	}
	if s.Started == nil || s.Ended == nil {
		return nil
	}
	var best *pairRow
	for i := range clients {
		if containsServer(clients[i], s) && closerThan(clients[i], best) {
			best = &clients[i]
		}
	}
	return best
}

// hostsByPair is the host of each pair id that a transport row carries; with several transports the lowest span id
// decides.
func hostsByPair(rows []pairRow, transports map[string]string) map[string]string {
	type entry struct{ transport, host string }
	byPair := map[string]entry{}
	for _, r := range rows {
		host, ok := transports[r.SpanID]
		if !ok || r.PairID == nil {
			continue
		}
		if known, seen := byPair[*r.PairID]; !seen || r.SpanID < known.transport {
			byPair[*r.PairID] = entry{r.SpanID, host}
		}
	}
	out := make(map[string]string, len(byPair))
	for pair, e := range byPair {
		out[pair] = e.host
	}
	return out
}

// twinClients is, for each client transport row, each row that shares the pair id of one, and each server row with no
// pair id, the span id of the client row whose call it is part of. One trace only.
func twinClients(rows []pairRow) map[string]string {
	var clients []pairRow
	for _, r := range rows {
		if r.Side == "client" && r.PairID == nil {
			clients = append(clients, r)
		}
	}
	transports := transportHosts(rows)
	out := make(map[string]string, len(transports))
	for k, v := range transports {
		out[k] = v
	}
	addPairedHosts(out, rows, hostsByPair(rows, transports))
	addUnpairedServers(out, rows, clients, transports)
	return out
}

// addPairedHosts gives each row that has a pair id the host of its pair, unless it has one already.
func addPairedHosts(out map[string]string, rows []pairRow, byPair map[string]string) {
	for _, r := range rows {
		if r.PairID == nil {
			continue
		}
		if found, ok := byPair[*r.PairID]; ok {
			if _, has := out[r.SpanID]; !has {
				out[r.SpanID] = found
			}
		}
	}
}

// addUnpairedServers gives each server row with no pair id the client row it is part of, or that row's transport host.
func addUnpairedServers(out map[string]string, rows, clients []pairRow, transports map[string]string) {
	for _, s := range rows {
		if s.Side != "server" || s.PairID != nil {
			continue
		}
		twin := twinOf(s, clients)
		if twin == nil {
			continue
		}
		if host, ok := transports[twin.SpanID]; ok {
			out[s.SpanID] = host
		} else {
			out[s.SpanID] = twin.SpanID
		}
	}
}

// callKeys is the logical call of each row, as a key: the rows of one call have one key. A row that folds into a client
// row has the key of that row; any other row with a pair id has `pair:<pair id>`; a row with neither is its own call,
// `<own prefix><span id>`. One trace only.
func callKeys(rows []pairRow, own string) map[string]string {
	twins := twinClients(rows)
	byID := make(map[string]pairRow, len(rows))
	for _, r := range rows {
		byID[r.SpanID] = r
	}
	keyOf := func(r pairRow) string {
		if r.PairID == nil {
			return own + r.SpanID
		}
		return "pair:" + *r.PairID
	}
	out := make(map[string]string, len(rows))
	for _, r := range rows {
		if host, ok := byID[twins[r.SpanID]]; ok {
			out[r.SpanID] = keyOf(host)
		} else {
			out[r.SpanID] = keyOf(r)
		}
	}
	return out
}

// groupCalls is the calls of a turn by logical key, in the order the keys first appear.
func groupCalls(calls []*DetailSpan) (keys []string, groups map[string][]*DetailSpan) {
	byKey := logicalKeys(calls)
	groups = map[string][]*DetailSpan{}
	for _, c := range calls {
		k, ok := byKey[c.SpanID]
		if !ok {
			k = c.SpanID
		}
		if _, seen := groups[k]; !seen {
			keys = append(keys, k)
		}
		groups[k] = append(groups[k], c)
	}
	return keys, groups
}
