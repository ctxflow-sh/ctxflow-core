package analytics

import (
	"slices"
	"sort"
	"time"
)

// The index lag. A change is a source version written to an index for the first time within retention: a source hash
// not written before for that source and index, else (no hash) a version label not written before. Its lag runs to
// that first write, from one of two starts that are never mixed: when the source changed (fromChange, declared on the
// parse) or, only for changes that do not say it, when the pipeline first read that version (fromRead).

const (
	modifiedUnlock     = "ctxflow.source_modified_at on the ingest.parse spans (when the source changed)"
	parseUnlock        = "ingest.parse spans with ctxflow.source_id and a source hash or version"
	noParses           = "Needs ingest.parse spans: none says which version of a source was read."
	nothingChanged     = "No source version was written to the index for the first time in this range, and none is waiting."
	noChangeInRange    = "No source version was written to the index for the first time in this range."
	noModifiedAt       = "Needs ctxflow.source_modified_at on ingest.parse: no change first written in this range says when its source changed."
	allChangesModified = "Every change first written in this range says when its source changed: there is nothing to measure from the read."
	noReadOfChanges    = "No ingest.parse span read the versions first written to the index in this range."
	onlyInitialLoad    = "The changes first written in this range that say when their source changed are older than their index (initial load): they are counted in initialLoad, and new changes will be measured."
	changedAfterWrite  = "ctxflow.source_modified_at is later than the write it should precede: check that it is when the source changed, and the clocks."
	nothingAfterChange = "Nothing to measure: each change first written in this range is older than its index (counted in initialLoad) or has a ctxflow.source_modified_at later than its write."
	readAfterWrite     = "The parse that read each of these versions started after the write: check the clocks of the ingestion spans."
)

// versionWrite is the first write of one version (hash, label or both) of a source to an index by one pipeline run.
type versionWrite struct {
	index, run, sourceID, hash, label string
	at                                time.Time
}

// versionRead is the first read of one version of a source, with the source change time its parse declared (or nil).
type versionRead struct {
	sourceID, hash, label string
	modifiedAt            *time.Time
	at                    time.Time
}

// indexLagInput is what the lag is computed from: the writes and reads before `to`, and the first write of each index.
type indexLagInput struct {
	writes     []versionWrite
	indexFirst map[string]time.Time
	reads      []versionRead
	from, to   time.Time
}

// sameVersion is true when two versions of one source are the same: the same hash, or the same label when either has
// no hash (the rule of ID stability).
func sameVersion(hash, label, otherHash, otherLabel string) bool {
	if hash != "" && otherHash != "" {
		return hash == otherHash
	}
	return label != "" && label == otherLabel
}

// runLabel is one version label of a source in one pipeline run and index.
type runLabel struct{ index, run, sourceID, label string }

// hashesByRunLabel is the hashes the writes of each index, run, source and label carry.
func hashesByRunLabel(writes []versionWrite) map[runLabel][]string {
	out := map[runLabel][]string{}
	for _, w := range writes {
		k := runLabel{w.index, w.run, w.sourceID, w.label}
		if w.hash != "" && w.label != "" && !slices.Contains(out[k], w.hash) {
			out[k] = append(out[k], w.hash)
		}
	}
	return out
}

// withRunHashes gives a write without hash the hash of the writes of its index, run and source with the same label, when
// there is only one; writes left without hash and label name no version and are dropped.
func withRunHashes(writes []versionWrite) []versionWrite {
	hashes := hashesByRunLabel(writes)
	out := []versionWrite{}
	for _, w := range writes {
		if of := hashes[runLabel{w.index, w.run, w.sourceID, w.label}]; w.hash == "" && len(of) == 1 {
			w.hash = of[0]
		}
		if w.hash != "" || w.label != "" {
			out = append(out, w)
		}
	}
	return out
}

// changedSources is the sources parsed or written in [from, to): the ones whose parses the lag reads.
func changedSources(parsed []string, writes []versionWrite, from, to time.Time) []string {
	out := slices.Clone(parsed)
	for _, w := range writes {
		if !w.at.Before(from) && w.at.Before(to) {
			out = append(out, w.sourceID)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// changes is the writes of [from, to) that bring a version the index did not have, one per change. A hash not written
// before is a change even when its label was already written without a hash (by another run): the hash says the
// content, and nothing says the earlier write had the same.
func changes(writes []versionWrite, from, to time.Time) []versionWrite {
	ordered := slices.Clone(writes)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].at.Before(ordered[j].at) })
	type key struct{ index, sourceID, value string }
	hashes, labels := map[key]bool{}, map[key]bool{}
	out := []versionWrite{}
	for _, w := range ordered {
		byHash, byLabel := key{w.index, w.sourceID, w.hash}, key{w.index, w.sourceID, w.label}
		seen := hashes[byHash]
		if w.hash == "" {
			seen = labels[byLabel]
		}
		if w.hash != "" {
			hashes[byHash] = true
		}
		if w.label != "" {
			labels[byLabel] = true
		}
		if !seen && !w.at.Before(from) && w.at.Before(to) {
			out = append(out, w)
		}
	}
	return out
}

// readOf is the first read of the version a write holds and the change time declared by a parse up to that write; ok
// is false when no parse read the version.
func readOf(w versionWrite, reads []versionRead) (first time.Time, modifiedAt *time.Time, ok bool) {
	var declaredAt time.Time
	for _, r := range reads {
		if !sameVersion(w.hash, w.label, r.hash, r.label) {
			continue
		}
		if !ok || r.at.Before(first) {
			first, ok = r.at, true
		}
		if r.modifiedAt != nil && !r.at.After(w.at) && (modifiedAt == nil || r.at.Before(declaredAt)) {
			modifiedAt, declaredAt = r.modifiedAt, r.at
		}
	}
	return first, modifiedAt, ok
}

// lagSamples are the measured lags in seconds of the changes, per start.
type lagSamples struct {
	fromChange, fromRead      []float64
	declared, undeclared      int
	initialLoad, firstWritten int
}

// add measures one change. A change whose source changed before the index had its first write is the initial load: an
// old corpus would show months. A negative lag is not measured.
func (s *lagSamples) add(w versionWrite, indexFirst time.Time, reads []versionRead) {
	s.firstWritten++
	readAt, modifiedAt, ok := readOf(w, reads)
	if !ok {
		return
	}
	start, samples := readAt, &s.fromRead
	if modifiedAt != nil {
		s.declared++
		if modifiedAt.Before(indexFirst) {
			s.initialLoad++
			return
		}
		start, samples = *modifiedAt, &s.fromChange
	} else {
		s.undeclared++
	}
	if lag := w.at.Sub(start).Seconds(); lag >= 0 {
		*samples = append(*samples, lag)
	}
}

// lagStatsOf is the count, median, p95 and maximum of the samples; the figures are null without samples.
func lagStatsOf(samples []float64) LagStats {
	out := LagStats{Measured: len(samples)}
	if len(samples) == 0 {
		return out
	}
	slices.Sort(samples)
	out.MedianSeconds = new(percentile(samples, 0.5))
	out.P95Seconds = new(percentile(samples, 0.95))
	out.MaxS = new(samples[len(samples)-1])
	return out
}

// pendingOf is the versions read in [from, to) and written to no index, and the age at `to` of the oldest, from its
// source change when declared, else from its first read.
func pendingOf(reads map[string][]versionRead, writes map[string][]versionWrite, from, to time.Time) LagPending {
	out := LagPending{}
	for sourceID, ofSource := range reads {
		for _, version := range versionsOf(ofSource) {
			if !version.readIn(from, to) || written(version.reads, writes[sourceID]) {
				continue
			}
			out.Count++
			if age := to.Sub(version.since()).Seconds(); age >= 0 && (out.OldestAgeS == nil || age > *out.OldestAgeS) {
				out.OldestAgeS = new(age)
			}
		}
	}
	return out
}

// readVersion is the reads of one version of a source.
type readVersion struct{ reads []versionRead }

// versionsOf groups the reads of one source by version: the hash, else the label.
func versionsOf(reads []versionRead) []readVersion {
	at := map[[2]string]int{}
	out := []readVersion{}
	for _, r := range reads {
		key := [2]string{r.hash, ""}
		if r.hash == "" {
			key[1] = r.label
		}
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, readVersion{})
		}
		out[i].reads = append(out[i].reads, r)
	}
	return out
}

func (v readVersion) readIn(from, to time.Time) bool {
	return slices.ContainsFunc(v.reads, func(r versionRead) bool { return !r.at.Before(from) && r.at.Before(to) })
}

// since is when the version started to wait: the first declared source change, else the first read.
func (v readVersion) since() time.Time {
	var read, modified time.Time
	for _, r := range v.reads {
		if read.IsZero() || r.at.Before(read) {
			read = r.at
		}
		if r.modifiedAt != nil && (modified.IsZero() || r.modifiedAt.Before(modified)) {
			modified = *r.modifiedAt
		}
	}
	if modified.IsZero() {
		return read
	}
	return modified
}

// written is true when a write holds the version of any of the reads.
func written(reads []versionRead, writes []versionWrite) bool {
	return slices.ContainsFunc(reads, func(r versionRead) bool {
		return slices.ContainsFunc(writes, func(w versionWrite) bool { return sameVersion(r.hash, r.label, w.hash, w.label) })
	})
}

// indexLagFigure is the index lag of the range; unavailable when nothing was first written and nothing is pending.
func indexLagFigure(in indexLagInput) Figure[IndexLag] {
	reads, writes := map[string][]versionRead{}, map[string][]versionWrite{}
	for _, r := range in.reads {
		reads[r.sourceID] = append(reads[r.sourceID], r)
	}
	resolved := withRunHashes(in.writes)
	for _, w := range resolved {
		writes[w.sourceID] = append(writes[w.sourceID], w)
	}
	samples := lagSamples{}
	for _, c := range changes(resolved, in.from, in.to) {
		samples.add(c, in.indexFirst[c.index], reads[c.sourceID])
	}
	pending := pendingOf(reads, writes, in.from, in.to)
	if samples.firstWritten == 0 && pending.Count == 0 {
		return unavailable[IndexLag](nothingChanged, nil, nil)
	}
	return available(IndexLag{
		FromChange:  fromChangeFigure(samples),
		FromRead:    fromReadFigure(samples),
		InitialLoad: samples.initialLoad,
		Pending:     pending,
	})
}

// fromChangeFigure is the lag from the source change; it needs a change that declares it, and is never approximated.
func fromChangeFigure(s lagSamples) Figure[LagStats] {
	switch {
	case len(s.fromChange) > 0:
		return available(lagStatsOf(s.fromChange))
	case s.declared > 0:
		return unavailable[LagStats](whyNoChangeLag(s), nil, nil)
	case s.undeclared > 0:
		hint := modifiedUnlock
		return unavailable[LagStats](noModifiedAt, &hint, signalGuidePath(SignalSourceReads))
	}
	return unavailable[LagStats](whyNoChange(s), nil, nil)
}

// whyNoChangeLag is why the changes that say when their source changed give no lag from it.
func whyNoChangeLag(s lagSamples) string {
	switch s.initialLoad {
	case s.declared:
		return onlyInitialLoad
	case 0:
		return changedAfterWrite
	}
	return nothingAfterChange
}

// whyNoChange is why no change can be measured at all: none was written, or no parse read the ones written.
func whyNoChange(s lagSamples) string {
	if s.firstWritten == 0 {
		return noChangeInRange
	}
	return noReadOfChanges
}

// fromReadFigure is the pipeline time of the changes that do not declare when the source changed.
func fromReadFigure(s lagSamples) Figure[LagStats] {
	switch {
	case len(s.fromRead) > 0:
		return available(lagStatsOf(s.fromRead))
	case s.undeclared > 0:
		return unavailable[LagStats](readAfterWrite, nil, nil)
	case s.declared > 0:
		return unavailable[LagStats](allChangesModified, nil, nil)
	}
	return unavailable[LagStats](whyNoChange(s), nil, nil)
}

// lagBlocked is why the lag cannot be computed from the signals of the environment; nil when it can. parses says
// whether the environment has a parse that names a source and a version.
func lagBlocked(present map[Signal]bool, parses bool) *unavailability {
	if why := missingWhy([]Signal{SignalIndexWrites, SignalSourceReads}, present); why != nil {
		return why
	}
	if !parses {
		hint := parseUnlock
		return &unavailability{reason: noParses, unlockedBy: &hint, docsPath: signalGuidePath(SignalSourceReads)}
	}
	return nil
}
