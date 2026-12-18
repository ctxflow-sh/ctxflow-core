package analytics

import (
	"fmt"
	"sort"
	"strings"
)

// C6 over a slice: the tally of the verdicts of its items and the reason it cannot be shown.

// c6ReasonState is the state each C6 reason implies; a pair outside this table is a bug.
var c6ReasonState = map[string]string{
	"source_deleted": stateStale, "chunk_deleted": stateStale, "hash_mismatch": stateStale, "hash_match": stateCurrent,
	"version_mismatch": stateStale, "version_match": stateCurrent, "not_verifiable": stateUnknown,
	"content_mismatch": stateAmbiguous, "hash_ambiguous": stateAmbiguous, "within_poll_window": stateAmbiguous,
	"resync_gap": stateAmbiguous, "multiple_sources": stateAmbiguous, "multiple_indexes": stateAmbiguous,
	"no_source_id": stateUnknown, "no_item_hash": stateUnknown, "source_not_observed": stateUnknown,
	"source_level_n1": stateUnknown, "no_published_hash": stateUnknown, "no_source_signal": stateUnknown,
	"no_retrieval_time": stateUnknown,
}

// c6Tally is the counts of the items of a slice by state.
type c6Tally struct {
	stale, current, ambiguous, total int
	knownN1, knownN2                 int
	unknown                          map[string]int
}

// add counts one item of the state and reason of v.
func (t *c6Tally) add(v Verdict) {
	t.total++
	switch v.SourceState {
	case stateUnknown:
		if t.unknown == nil {
			t.unknown = map[string]int{}
		}
		t.unknown[v.SourceReasonCode]++
	case stateAmbiguous:
		t.ambiguous++
	default:
		if v.SourceState == stateStale {
			t.stale++
		} else {
			t.current++
		}
		switch {
		case v.PublishedLevel == nil:
		case *v.PublishedLevel == "N1":
			t.knownN1++
		case *v.PublishedLevel == "N2":
			t.knownN2++
		}
	}
}

// unknownGroups is the unknown items by reason, most frequent first (then by code), with the text and what unlocks each.
func (t *c6Tally) unknownGroups() []C6Unknown {
	out := make([]C6Unknown, 0, len(t.unknown))
	for code, n := range t.unknown {
		out = append(out, C6Unknown{ReasonCode: code, Reason: lineageReasonText[code], Count: n, UnlockedBy: unlockedByOf(code)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].ReasonCode < out[j].ReasonCode
	})
	return out
}

// c6Unavailable is why C6 cannot be shown (no known item) and what unlocks it; nil when it can be.
func c6Unavailable(c C6Coverage) *why {
	if c.Known > 0 {
		return nil
	}
	if c.Total == 0 {
		return &why{reason: "Nothing to count: no retrieved item in this slice"}
	}
	parts := make([]string, 0, len(c.Unknown)+1)
	for _, u := range c.Unknown {
		parts = append(parts, fmt.Sprintf("%d %s", u.Count, u.ReasonCode))
	}
	detail := strings.Join(parts, ", ")
	var tail []string
	if detail != "" {
		tail = append(tail, detail)
	}
	if c.Ambiguous > 0 {
		tail = append(tail, fmt.Sprintf("%d ambiguous", c.Ambiguous))
	}
	w := &why{reason: fmt.Sprintf("No retrieved item has a known source state (0 of %d): %s", c.Total, strings.Join(tail, ", "))}
	if len(c.Unknown) > 0 {
		w.unlockedBy = c.Unknown[0].UnlockedBy
	}
	return w
}

// staleAcc is a source served stale: the turns it was served in and whether it was deleted.
type staleAcc struct {
	turns   map[string]bool
	deleted bool
}

// dayAcc is the turns of one UTC day with a known item, and those with a stale one.
type dayAcc struct{ known, stale map[string]bool }

// c6Fold accumulates the evaluated items of a slice.
type c6Fold struct {
	tally                c6Tally
	sources, knownSource map[string]bool
	staleBy              map[string]*staleAcc
	turnsKnown           map[string]bool
	turnsStale           map[string]bool
	staleOrder           []string
	days                 map[string]*dayAcc
}

func newC6Fold() *c6Fold {
	return &c6Fold{
		sources: map[string]bool{}, knownSource: map[string]bool{}, staleBy: map[string]*staleAcc{},
		turnsKnown: map[string]bool{}, turnsStale: map[string]bool{}, days: map[string]*dayAcc{},
	}
}

// add folds one item with its verdict.
func (f *c6Fold) add(item sliceItem, e EvaluatedItem) {
	f.tally.add(e.Verdict)
	key := e.Subject.SourceKey
	if key == nil {
		key = e.Subject.SourceID
	}
	if e.Subject.SourceID != nil && key != nil {
		f.sources[*key] = true
	}
	stale := e.Verdict.SourceState == stateStale
	known := stale || e.Verdict.SourceState == stateCurrent
	if known && key != nil {
		f.knownSource[*key] = true
	}
	if known {
		f.turnsKnown[item.turn] = true
	}
	if stale {
		f.addStale(item.turn, e)
	}
	if known && item.occurredAt != nil {
		day := item.occurredAt.UTC().Format("2006-01-02")
		d := f.days[day]
		if d == nil {
			d = &dayAcc{known: map[string]bool{}, stale: map[string]bool{}}
			f.days[day] = d
		}
		d.known[item.turn] = true
		if stale {
			d.stale[item.turn] = true
		}
	}
}

// addStale records a stale item of a turn.
func (f *c6Fold) addStale(turn string, e EvaluatedItem) {
	if !f.turnsStale[turn] {
		f.turnsStale[turn] = true
		f.staleOrder = append(f.staleOrder, turn)
	}
	id := e.Subject.SourceID
	if id == nil {
		return
	}
	acc := f.staleBy[*id]
	if acc == nil {
		acc = &staleAcc{turns: map[string]bool{}}
		f.staleBy[*id] = acc
	}
	acc.turns[turn] = true
	code := e.Verdict.SourceReasonCode
	acc.deleted = acc.deleted || code == "source_deleted" || code == "chunk_deleted"
}

// staleSources is the sources served stale, most turns first.
func (f *c6Fold) staleSources() []StaleSource {
	out := make([]StaleSource, 0, len(f.staleBy))
	for id, acc := range f.staleBy {
		out = append(out, StaleSource{SourceID: id, Turns: len(acc.turns), Deleted: acc.deleted})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Turns != out[j].Turns {
			return out[i].Turns > out[j].Turns
		}
		return out[i].SourceID < out[j].SourceID
	})
	return out
}

// turnDays is the turns with a known item and with a stale one per UTC day, oldest first.
func (f *c6Fold) turnDays() []C6TurnDay {
	out := make([]C6TurnDay, 0, len(f.days))
	for day, d := range f.days {
		out = append(out, C6TurnDay{Day: day, Known: len(d.known), Stale: len(d.stale)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Day < out[j].Day })
	return out
}

// aggregate is the C6 of the folded items.
func (f *c6Fold) aggregate(truncated bool, opts C6Options) C6Aggregate {
	t := &f.tally
	agg := C6Aggregate{
		Stale: t.stale, Current: t.current,
		Coverage: C6Coverage{
			Total: t.total, Known: t.stale + t.current, Ambiguous: t.ambiguous, Unknown: t.unknownGroups(),
			KnownN1: t.knownN1, KnownN2: t.knownN2, SourcesKnown: len(f.knownSource), SourcesRetrieved: len(f.sources), Truncated: truncated,
		},
	}
	if opts.StaleSources != nil {
		list := f.staleSources()
		agg.StaleSourcesTotal = len(list)
		agg.StaleSources = list[:min(len(list), max(*opts.StaleSources, 0))]
	}
	if opts.TurnCounts {
		agg.HasTurnCounts, agg.TurnsKnown, agg.TurnsStale, agg.TurnDays = true, len(f.turnsKnown), len(f.turnsStale), f.turnDays()
	}
	if opts.StaleTurns {
		agg.StaleTurns = append(make([]string, 0, len(f.staleOrder)), f.staleOrder...)
	}
	return agg
}
