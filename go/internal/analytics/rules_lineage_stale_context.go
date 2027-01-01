package analytics

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Stale context over a slice: the tally of the verdicts of its items and the reason it cannot be shown.

// sourceReasonState is the state each source state reason implies; a pair outside this table is a bug.
var sourceReasonState = map[string]string{
	"source_deleted": stateStale, "chunk_deleted": stateStale, "hash_mismatch": stateStale, "hash_match": stateCurrent,
	"version_mismatch": stateStale, "version_match": stateCurrent, "not_verifiable": stateUnknown,
	"content_mismatch": stateAmbiguous, "hash_ambiguous": stateAmbiguous, "within_poll_window": stateAmbiguous,
	"resync_gap": stateAmbiguous, "multiple_sources": stateAmbiguous, "multiple_indexes": stateAmbiguous,
	"no_source_id": stateUnknown, "no_item_hash": stateUnknown, "source_not_observed": stateUnknown,
	"source_level_versions_only": stateUnknown, "no_published_hash": stateUnknown, "no_source_signal": stateUnknown,
	"no_retrieval_time": stateUnknown,
}

// sourceStateTally is the counts of the items of a slice by state.
type sourceStateTally struct {
	stale, current, ambiguous, total      int
	knownVersionsOnly, knownContentHashes int
	unknown                               map[string]int
}

// add counts one item of the state and reason of v.
func (t *sourceStateTally) add(v Verdict) {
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
		case *v.PublishedLevel == levelVersionsOnly:
			t.knownVersionsOnly++
		case *v.PublishedLevel == levelContentHashes:
			t.knownContentHashes++
		}
	}
}

// unknownGroups is the unknown items by reason, most frequent first (then by code), with the text and what unlocks each.
func (t *sourceStateTally) unknownGroups() []StaleContextUnknown {
	out := make([]StaleContextUnknown, 0, len(t.unknown))
	for code, n := range t.unknown {
		out = append(out, StaleContextUnknown{ReasonCode: code, Reason: lineageReasonText[code], Count: n, UnlockedBy: unlockedByOf(code)})
	}
	slices.SortStableFunc(out, func(a, b StaleContextUnknown) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(a.ReasonCode, b.ReasonCode))
	})
	return out
}

// staleContextUnavailable is why stale context cannot be shown (no known item) and what unlocks it; nil when it can be.
func staleContextUnavailable(c StaleContextCoverage) *unavailability {
	if c.Known > 0 {
		return nil
	}
	if c.Total == 0 {
		return &unavailability{reason: "Nothing to count: no retrieved item in this slice"}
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
	w := &unavailability{reason: fmt.Sprintf("No retrieved item has a known source state (0 of %d): %s", c.Total, strings.Join(tail, ", "))}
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

// staleContextFold accumulates the evaluated items of a slice.
type staleContextFold struct {
	tally                sourceStateTally
	sources, knownSource map[string]bool
	staleBy              map[string]*staleAcc
	turnsKnown           map[string]bool
	turnsStale           map[string]bool
	staleOrder           []string
	days                 map[string]*dayAcc
	itemDays             map[string]*StaleContextItemDay
	// itemPeriod is the ItemPeriod of the options.
	itemPeriod time.Duration
}

func newStaleContextFold() *staleContextFold {
	return &staleContextFold{
		sources: map[string]bool{}, knownSource: map[string]bool{}, staleBy: map[string]*staleAcc{},
		turnsKnown: map[string]bool{}, turnsStale: map[string]bool{}, days: map[string]*dayAcc{},
		itemDays: map[string]*StaleContextItemDay{},
	}
}

// add folds one item with its verdict.
func (f *staleContextFold) add(item sliceItem, e EvaluatedItem) {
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
	if known {
		f.addDays(item, stale)
	}
}

// addDays counts an item of known state, and its turn, on the day of its call, or the item on the bucket of its call.
func (f *staleContextFold) addDays(item sliceItem, stale bool) {
	if f.itemPeriod > 0 {
		if item.receivedAt != nil {
			f.addItemDay(strconv.FormatInt(bucketOf(*item.receivedAt, f.itemPeriod), 10), stale)
		}
		return
	}
	if item.occurredAt == nil {
		return
	}
	day := item.occurredAt.UTC().Format("2006-01-02")
	f.addItemDay(day, stale)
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

// addItemDay counts one item of known state on a day.
func (f *staleContextFold) addItemDay(day string, stale bool) {
	d := f.itemDays[day]
	if d == nil {
		d = &StaleContextItemDay{Day: day}
		f.itemDays[day] = d
	}
	d.Known++
	if stale {
		d.Stale++
	}
}

// sortedItemDays is the items of known state and the stale ones per UTC day, oldest first.
func (f *staleContextFold) sortedItemDays() []StaleContextItemDay {
	out := make([]StaleContextItemDay, 0, len(f.itemDays))
	for _, d := range f.itemDays {
		out = append(out, *d)
	}
	slices.SortFunc(out, func(a, b StaleContextItemDay) int { return cmp.Compare(a.Day, b.Day) })
	return out
}

// addStale records a stale item of a turn.
func (f *staleContextFold) addStale(turn string, e EvaluatedItem) {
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
func (f *staleContextFold) staleSources() []StaleSource {
	out := make([]StaleSource, 0, len(f.staleBy))
	for id, acc := range f.staleBy {
		out = append(out, StaleSource{SourceID: id, Turns: len(acc.turns), Deleted: acc.deleted})
	}
	slices.SortStableFunc(out, func(a, b StaleSource) int {
		return cmp.Or(cmp.Compare(b.Turns, a.Turns), cmp.Compare(a.SourceID, b.SourceID))
	})
	return out
}

// turnDays is the turns with a known item and with a stale one per UTC day, oldest first.
func (f *staleContextFold) turnDays() []StaleContextTurnDay {
	out := make([]StaleContextTurnDay, 0, len(f.days))
	for day, d := range f.days {
		out = append(out, StaleContextTurnDay{Day: day, Known: len(d.known), Stale: len(d.stale)})
	}
	slices.SortStableFunc(out, func(a, b StaleContextTurnDay) int { return cmp.Compare(a.Day, b.Day) })
	return out
}

// aggregate is the stale context of the folded items.
func (f *staleContextFold) aggregate(truncated bool, opts StaleContextOptions) StaleContextAggregate {
	t := &f.tally
	agg := StaleContextAggregate{
		Stale: t.stale, Current: t.current,
		Coverage: StaleContextCoverage{
			Total: t.total, Known: t.stale + t.current, Ambiguous: t.ambiguous, Unknown: t.unknownGroups(),
			KnownVersionsOnly: t.knownVersionsOnly, KnownContentHashes: t.knownContentHashes, SourcesKnown: len(f.knownSource), SourcesRetrieved: len(f.sources), Truncated: truncated,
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
	if opts.ItemDays {
		agg.ItemDays = f.sortedItemDays()
	}
	if opts.StaleTurns {
		agg.StaleTurns = append(make([]string, 0, len(f.staleOrder)), f.staleOrder...)
	}
	return agg
}
