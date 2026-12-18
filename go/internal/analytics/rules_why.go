package analytics

// unavailableWhy is why a metric or an omission kind is unavailable and what unlocks it: the missing signals first,
// else no retrieval call when it needs one; nil when it is available.
func unavailableWhy(requires []Signal, needsRetrieval bool, present map[Signal]bool, hasRetrieval bool) *why {
	if m := missing(requires, present); len(m) > 0 {
		return &why{reason: missingSignalsReason(m), unlockedBy: strp(missingSignalsUnlockedBy(m))}
	}
	if needsRetrieval && !hasRetrieval {
		return &why{reason: noRetrievalReason, unlockedBy: strp(signalCatalog[SignalRetrievalIDs].unlockedBy)}
	}
	return nil
}

// unavailableWithout is unavailableWhy for a reader that needs signals only, no retrieval call.
func unavailableWithout(requires []Signal, present map[Signal]bool) *why {
	return unavailableWhy(requires, false, present, false)
}
