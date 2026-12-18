package analytics

import (
	"context"
	"fmt"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
)

const (
	// maxC6Items is the most items of a slice a C6 aggregate evaluates; the coverage says when the slice has more.
	maxC6Items = 20_000
	// callsPerItemBudget is the tool spans one evaluated item may cost: the read looks at this many times the item cap,
	// newest first.
	callsPerItemBudget = 4
	// probeItems is the retrieved items the availability probe evaluates before it falls back to the full aggregate.
	probeItems = 500
)

// lineageSignals is the signals of the environment that the verdicts depend on: S9 (index writes) and S10 (source reads).
type lineageSignals struct{ hasS9, hasS10 bool }

// signalsOfLineage reads the signals S9 and S10 of the environment.
func signalsOfLineage(ctx context.Context, tx db.TenantTx, env db.Environment) (lineageSignals, error) {
	present, err := loadSignals(ctx, tx, env)
	if err != nil {
		return lineageSignals{}, err
	}
	return lineageSignals{hasS9: present[S9], hasS10: present[S10]}, nil
}

// evaluateWith is evaluateItems with the signals of the environment when the caller already has them (nil: read them).
func evaluateWith(ctx context.Context, tx db.TenantTx, env db.Environment, items []LineageItem, sig *lineageSignals) ([]EvaluatedItem, error) {
	if len(items) == 0 {
		return []EvaluatedItem{}, nil
	}
	// Compiling the lineage queries costs more than running them.
	if err := tx.SetLocal(ctx, db.JIT(false)); err != nil {
		return nil, err
	}
	if sig == nil {
		read, err := signalsOfLineage(ctx, tx, env)
		if err != nil {
			return nil, err
		}
		sig = &read
	}
	chunkEvents, err := indexEventsOfItems(ctx, tx, env, items, sig.hasS9)
	if err != nil {
		return nil, err
	}
	lenv, err := lineageEnvOf(ctx, tx, env, *sig, chunkEvents)
	if err != nil {
		return nil, err
	}
	subjects := make([]evalSubject, len(items))
	for n, item := range items {
		subjects[n] = subjectOf(item, chunkEvents[item.ItemRef])
	}
	sourcesOf := map[string]map[string]*sourceGroups{}
	for _, kind := range []string{"document", "record"} {
		if sourcesOf[kind], err = loadSourceGroups(ctx, tx, env, kind, sig.hasS10, sourceKeysOf(subjects, items, kind)); err != nil {
			return nil, err
		}
	}
	return verdictsOf(lenv, items, subjects, chunkEvents, sourcesOf)
}

// lineageEnvOf is the facts of the environment a verdict needs: the signals and the first event time of each index.
func lineageEnvOf(ctx context.Context, tx db.TenantTx, env db.Environment, sig lineageSignals, chunkEvents map[string][]indexEvt) (lineageEnv, error) {
	lenv := lineageEnv{hasS9: sig.hasS9, hasS10: sig.hasS10, firstObs: map[string]int64{}}
	names := indexNamesOfEvents(chunkEvents)
	if !sig.hasS9 || len(names) == 0 {
		return lenv, nil
	}
	var err error
	lenv.firstObs, err = loadLineageFirstObserved(ctx, tx, env, names)
	return lenv, err
}

// verdictsOf is the verdict of each item over the events read for all of them.
func verdictsOf(lenv lineageEnv, items []LineageItem, subjects []evalSubject, chunkEvents map[string][]indexEvt, sourcesOf map[string]map[string]*sourceGroups) ([]EvaluatedItem, error) {
	out := make([]EvaluatedItem, len(items))
	for n, s := range subjects {
		var sources *sourceGroups
		if s.sourceKey != nil {
			sources = sourcesOf[eventKindOf(items[n].Kind)][*s.sourceKey]
		}
		v := lineageVerdict(s, lenv, chunkEvents[s.itemRef], sources)
		if c6ReasonState[v.SourceReasonCode] != v.SourceState {
			return nil, fmt.Errorf("lineage: reason %s does not give state %s", v.SourceReasonCode, v.SourceState)
		}
		out[n] = EvaluatedItem{Subject: itemSubjectOf(s), Verdict: v, Latest: latestSourceEvent(lenv, s, sources)}
	}
	return out, nil
}

// indexEventsOfItems is the index events of the chunks among the items, by chunk id; none without S9.
func indexEventsOfItems(ctx context.Context, tx db.TenantTx, env db.Environment, items []LineageItem, hasS9 bool) (map[string][]indexEvt, error) {
	seen := map[string]bool{}
	var ids []string
	for _, item := range items {
		if item.Kind == "chunk" && !seen[item.ItemRef] {
			seen[item.ItemRef] = true
			ids = append(ids, item.ItemRef)
		}
	}
	if !hasS9 || len(ids) == 0 {
		return map[string][]indexEvt{}, nil
	}
	writes, err := loadLineageChunkWrites(ctx, tx, env, ids)
	if err != nil {
		return nil, err
	}
	return indexEventsOf(writes), nil
}

// indexNamesOfEvents is the distinct index names of the events.
func indexNamesOfEvents(events map[string][]indexEvt) []string {
	seen := map[string]bool{}
	var names []string
	for _, list := range events {
		for _, e := range list {
			if !seen[e.indexName] {
				seen[e.indexName] = true
				names = append(names, e.indexName)
			}
		}
	}
	return names
}

// loadSourceGroups is the source events of these keys and event kind, by source id; none without S10.
func loadSourceGroups(ctx context.Context, tx db.TenantTx, env db.Environment, kind string, hasS10 bool, keys []string) (map[string]*sourceGroups, error) {
	if !hasS10 || len(keys) == 0 {
		return map[string]*sourceGroups{}, nil
	}
	if kind == "record" {
		writes, err := loadLineageRecordWrites(ctx, tx, env, keys)
		return recordEventsOf(writes), err
	}
	reads, err := loadLineageDocumentReads(ctx, tx, env, keys)
	return documentEventsOf(reads), err
}

// aggregateC6 is C6 of the retrieved items of the scope, one per (turn, item); sig is the signals when the caller has them.
func aggregateC6(ctx context.Context, tx db.TenantTx, env db.Environment, scope C6Scope, opts C6Options, sig *lineageSignals) (C6Aggregate, error) {
	items, truncated, err := loadSliceItems(ctx, tx, env, scope, maxC6Items, callsPerItemBudget)
	if err != nil {
		return C6Aggregate{}, err
	}
	evaluated, err := evaluateWith(ctx, tx, env, lineageItemsOf(items), sig)
	if err != nil {
		return C6Aggregate{}, err
	}
	fold := newC6Fold()
	for n, e := range evaluated {
		fold.add(items[n], e)
	}
	return fold.aggregate(truncated, opts), nil
}

// lineageItemsOf is the items of the slice as the engine takes them.
func lineageItemsOf(items []sliceItem) []LineageItem {
	out := make([]LineageItem, len(items))
	for i, it := range items {
		out[i] = it.LineageItem
	}
	return out
}

// availabilityOfC6 probes the newest items of the scope for one with a known state and only when none has one reads the full
// aggregate, which gives the reason (and may find an older item).
func availabilityOfC6(ctx context.Context, tx db.TenantTx, env db.Environment, scope C6Scope) (*why, error) {
	sig, err := signalsOfLineage(ctx, tx, env)
	if err != nil {
		return nil, err
	}
	items, err := loadProbeItems(ctx, tx, env, scope, probeItems)
	if err != nil {
		return nil, err
	}
	evaluated, err := evaluateWith(ctx, tx, env, lineageItemsOf(items), &sig)
	if err != nil {
		return nil, err
	}
	for _, e := range evaluated {
		if e.Verdict.SourceState == stateCurrent || e.Verdict.SourceState == stateStale {
			return nil, nil
		}
	}
	agg, err := aggregateC6(ctx, tx, env, scope, C6Options{}, &sig)
	if err != nil {
		return nil, err
	}
	return c6Unavailable(agg.Coverage), nil
}
