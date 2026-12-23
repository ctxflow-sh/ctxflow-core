package analytics

import (
	"cmp"
	"slices"
	"time"
)

// The index lag. A change is a source version written to an index for the first time within retention: a source hash
// not written before for that source and index, else (no hash) a version label not written before. Its lag runs to
// that first write, from one of two starts that are never mixed: when the source changed (fromChange, declared on the
// parse) or, only for changes that do not say it, when the pipeline first read that version (fromRead). Another pipeline may
// have read it long before for its own index: that read counts only when the pipeline of the write reported none before it.

const (
	modifiedUnlock     = "ctxflow.source_modified_at on the ingest.parse spans (when the source changed)"
	parseUnlock        = "ingest.parse spans with ctxflow.source_id and a source hash or version"
	noParses           = "Needs ingest.parse spans: none says which version of a source was read."
	nothingChanged     = "No source version was written to the index for the first time in this range, and none is waiting."
	noChangeInRange    = "No source version was written to the index for the first time in this range."
	noModifiedAt       = "Needs ctxflow.source_modified_at on ingest.parse: no change first written in this range says when its source changed."
	allChangesModified = "Every change first written in this range says when its source changed: there is nothing to measure from the read."
	modifiedOrUnread   = "The changes in this range that a parse read say when their source changed, so they are not measured from the read. The others have no ingest.parse span with the same source id and the same hash or version as the write."
	noReadOfChanges    = "No ingest.parse span has the same source id and the same hash or version as the writes first made in this range."
	onlyInitialLoad    = "The changes in this range that say when their source changed are older than the first write of their index: they are the initial load. Newer changes will be measured."
	changedAfterWrite  = "The changes in this range that say when their source changed give a time later than the write: check that ctxflow.source_modified_at is when the source changed, and the clocks."
	nothingAfterChange = "The changes in this range that say when their source changed are either older than the first write of their index (initial load) or give a time later than the write."
	lateModifiedAt     = "The ingest.parse spans that say when the source changed started after the write: check the clocks of the ingestion spans."
	lateOrNoModifiedAt = "Some changes first written in this range have no ctxflow.source_modified_at on their ingest.parse, and for others the parse that gives it started after the write: check the clocks of the ingestion spans."
	noUsableModifiedAt = "No change in this range can be measured from its source change: each change time sent is older than the first write of its index (initial load), is later than the write, or is on a parse that started after the write."
	readAfterWrite     = "The changes that would be measured from the read were written before their parse started: check the clocks of the ingestion spans."
)

// versionWrite is the first write of one version (hash, label or both) of a source to an index by one pipeline run;
// seq is its first ledger position, which settles ties at one instant.
type versionWrite struct {
	index, run, sourceID, hash, label string
	at                                time.Time
	seq                               int64
}

// versionRead is the reads of one version of a source by one pipeline whose parses declared one source change time (or
// none): the first (at) and the last; index is the name of the index that pipeline writes, seq their first ledger position.
type versionRead struct {
	index, sourceID, hash, label string
	modifiedAt                   *time.Time
	at, lastAt                   time.Time
	seq                          int64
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

// compareWrites puts two writes in the order they happened: by time, then ledger position. One upsert can write a version
// both with and without its hash: the one with it goes first, so that the other is not a second change.
func compareWrites(a, b versionWrite) int {
	return cmp.Or(a.at.Compare(b.at), cmp.Compare(a.seq, b.seq), cmp.Compare(b.hash, a.hash),
		cmp.Compare(a.label, b.label), cmp.Compare(a.index, b.index), cmp.Compare(a.run, b.run))
}

// changes is the writes of [from, to) that bring a version the index did not have, one per change. A hash not written
// before is a change even when its label was already written without a hash (by another run): the hash says the
// content, and nothing says the earlier write had the same.
func changes(writes []versionWrite, from, to time.Time) []versionWrite {
	ordered := slices.Clone(writes)
	slices.SortFunc(ordered, compareWrites)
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
// is false when no parse read the version. The read is the one of the pipeline that wrote when it has one up to the
// write, else that of any pipeline (one service may read and another write). The change time is a fact of the source, so
// any pipeline can declare it.
func readOf(w versionWrite, reads []versionRead) (first time.Time, modifiedAt *time.Time, ok bool) {
	var declared versionRead
	own := false
	for _, r := range reads {
		if !sameVersion(w.hash, w.label, r.hash, r.label) {
			continue
		}
		ofWriter := r.index == w.index && !r.at.After(w.at)
		if !ok || (ofWriter && !own) || (ofWriter == own && r.at.Before(first)) {
			first, ok, own = r.at, true, ofWriter
		}
		earlier := modifiedAt == nil || cmp.Or(r.at.Compare(declared.at), cmp.Compare(r.seq, declared.seq)) < 0
		if r.modifiedAt != nil && !r.at.After(w.at) && earlier {
			modifiedAt, declared = r.modifiedAt, r
		}
	}
	return first, modifiedAt, ok
}

// declaresChange is true when a parse of the version a write holds says when its source changed.
func declaresChange(w versionWrite, reads []versionRead) bool {
	return slices.ContainsFunc(reads, func(r versionRead) bool {
		return r.modifiedAt != nil && sameVersion(w.hash, w.label, r.hash, r.label)
	})
}

// lagSamples are the measured lags in seconds of the changes, per start.
type lagSamples struct {
	fromChange, fromRead      []float64
	declared, undeclared      int
	initialLoad, firstWritten int
	// late counts the undeclared changes whose change time is only on parses that started after the write.
	late int
}

// unread is the changes no parse read.
func (s lagSamples) unread() int { return s.firstWritten - s.declared - s.undeclared }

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
		if readAt.After(w.at) && declaresChange(w, reads) {
			s.late++
		}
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
			// Written is told by the reads of the version itself, not by the unhashed ones it shares with others.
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

// readVersion is the reads of one version of a source. Those of its label without a hash are reads of every version
// with a hash that has the label: they say nothing about which.
type readVersion struct{ reads, unhashed []versionRead }

// all is the reads of the version.
func (v readVersion) all() []versionRead { return append(slices.Clone(v.reads), v.unhashed...) }

// versionsOf groups the reads of one source into versions: one per hash, and one per label that no hashed read has.
func versionsOf(reads []versionRead) []readVersion {
	at := map[[2]string]*readVersion{}
	labelled := map[string][]*readVersion{}
	out := []*readVersion{}
	version := func(hash, label string) *readVersion {
		key := [2]string{hash, label}
		if at[key] == nil {
			at[key] = &readVersion{}
			out = append(out, at[key])
		}
		return at[key]
	}
	for _, r := range reads {
		if r.hash == "" {
			continue
		}
		v := version(r.hash, "")
		v.reads = append(v.reads, r)
		if r.label != "" && !slices.Contains(labelled[r.label], v) {
			labelled[r.label] = append(labelled[r.label], v)
		}
	}
	for _, r := range reads {
		if r.hash == "" {
			addUnhashed(r, labelled[r.label], version)
		}
	}
	values := make([]readVersion, len(out))
	for i, v := range out {
		values[i] = *v
	}
	return values
}

// addUnhashed gives a read without hash to the versions with a hash that have its label, else to the label's own.
func addUnhashed(r versionRead, hashed []*readVersion, version func(hash, label string) *readVersion) {
	for _, v := range hashed {
		v.unhashed = append(v.unhashed, r)
	}
	if len(hashed) == 0 {
		v := version("", r.label)
		v.reads = append(v.reads, r)
	}
}

func (v readVersion) readIn(from, to time.Time) bool {
	return slices.ContainsFunc(v.all(), func(r versionRead) bool { return !r.lastAt.Before(from) && r.at.Before(to) })
}

// since is when the version started to wait: the first declared source change, else the first read.
func (v readVersion) since() time.Time {
	var read, modified time.Time
	for _, r := range v.all() {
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
	case s.late > 0 && s.late == s.undeclared:
		return unavailable[LagStats](lateModifiedAt, nil, nil)
	case s.undeclared > 0:
		hint, reason := modifiedUnlock, noModifiedAt
		if s.late > 0 {
			reason = lateOrNoModifiedAt
		}
		return unavailable[LagStats](reason, &hint, signalGuidePath(SignalSourceReads))
	}
	return unavailable[LagStats](whyNoChange(s), nil, nil)
}

// whyNoChangeLag is why the changes that say when their source changed give no lag from it.
func whyNoChangeLag(s lagSamples) string {
	if s.late > 0 {
		return noUsableModifiedAt
	}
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
	case s.declared == 0:
		return unavailable[LagStats](whyNoChange(s), nil, nil)
	case s.unread() > 0:
		return unavailable[LagStats](modifiedOrUnread, nil, nil)
	}
	return unavailable[LagStats](allChangesModified, nil, nil)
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
