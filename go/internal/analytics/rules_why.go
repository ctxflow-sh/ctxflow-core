package analytics

// unavailableWhy is why a metric or an omission kind is unavailable and what unlocks it: the missing signals first,
// else no retrieval call when it needs one; nil when it is available.
func unavailableWhy(requires []Signal, needsRetrieval bool, present map[Signal]bool, hasRetrieval bool) *unavailability {
	if m := missing(requires, present); len(m) > 0 {
		return &unavailability{reason: missingSignalsReason(m), unlockedBy: strp(missingSignalsUnlockedBy(m))}
	}
	if needsRetrieval && !hasRetrieval {
		return &unavailability{reason: noRetrievalReason, unlockedBy: strp(signalCatalog[SignalRetrievalIDs].unlockedBy)}
	}
	return nil
}

// unavailableWithout is unavailableWhy for a reader that needs signals only, no retrieval call.
func unavailableWithout(requires []Signal, present map[Signal]bool) *unavailability {
	return unavailableWhy(requires, false, present, false)
}
