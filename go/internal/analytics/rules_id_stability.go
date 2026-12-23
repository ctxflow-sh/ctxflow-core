package analytics

const (
	idModeDefault       = "default"
	idModeDeterministic = "deterministic"
	idModeUnknown       = "unknown"

	nothingReingested = "Nothing was re-ingested unchanged in this range: no chunk text of a source version was written again with the same id mode."
	nothingOfIDMode   = "No source version was re-ingested unchanged with this id mode in this range."
	noTextHashes      = "Text hashes are needed: the chunks of the re-ingested versions carry none, so it cannot be told which chunk kept its id."
	textHashUnlock    = "ctxflow.chunks.text_hashes on the index writes (the ctxflow SDK sends them)"
)

// idStabilityFigure is the ID stability per id mode: `default` and `deterministic` always, `unknown` only with data.
// The figure is unavailable when no row has a chunk to compare.
func idStabilityFigure(comparisons []idComparison) Figure[[]IDStabilityRow] {
	modes := map[string]idComparison{}
	compared, unhashed := int64(0), false
	for _, c := range comparisons {
		mode := idModeOf(c.IDMode)
		sum := modes[mode]
		sum.Repeated += c.Repeated
		sum.Kept += c.Kept
		sum.Unhashed = sum.Unhashed || c.Unhashed
		modes[mode] = sum
		compared += c.Repeated
		unhashed = unhashed || c.Unhashed
	}
	if compared == 0 {
		if unhashed {
			hint := textHashUnlock
			return unavailable[[]IDStabilityRow](noTextHashes, &hint, signalGuidePath(SignalIndexWrites))
		}
		return unavailable[[]IDStabilityRow](nothingReingested, nil, nil)
	}
	rows := []IDStabilityRow{}
	for _, mode := range []string{idModeDefault, idModeDeterministic, idModeUnknown} {
		sum := modes[mode]
		if mode == idModeUnknown && sum.Repeated == 0 && !sum.Unhashed {
			continue
		}
		rows = append(rows, IDStabilityRow{IDMode: mode, Stability: idModeStability(sum)})
	}
	return available(rows)
}

// idModeOf is the listed id mode of a declared one.
func idModeOf(declared string) string {
	if declared == idModeDefault || declared == idModeDeterministic {
		return declared
	}
	return idModeUnknown
}

// idModeStability is the stability of one id mode: kept over repeated, or the reason there is nothing to compare.
func idModeStability(c idComparison) Figure[Ratio] {
	switch {
	case c.Repeated > 0:
		return available(ratioOf(int(c.Kept), int(c.Repeated)))
	case c.Unhashed:
		hint := textHashUnlock
		return unavailable[Ratio](noTextHashes, &hint, signalGuidePath(SignalIndexWrites))
	}
	return unavailable[Ratio](nothingOfIDMode, nil, nil)
}
