package main

import (
	"fmt"
	"slices"
	"time"
	"unicode/utf16"
)

const (
	dayMs  = 86_400_000.0
	hourMs = 3_600_000.0

	ingestService = "kb-ingest"
	pipelineName  = "kb-ingest"
	embedModel    = "intfloat/multilingual-e5-small"
	chunkerName   = "llamaindex-sentence-128-20"
)

// runPlan is what one ingestion run does with the corpus.
type runPlan struct {
	id      string
	startMs float64
	// changed holds the documents that changed in this run, with the revision they get; the others are skipped.
	changed map[string]string
	// rewritten holds the documents that are written again with the revision the index already has.
	rewritten []string
	// modified says how long before the run the source of a changed document changed; a document without an entry
	// does not say it.
	modified map[string]float64
	// reingest means the run rebuilds an index that already has chunks.
	reingest bool
	// fails means the embed step is retried and the write to the index fails.
	fails bool
}

// indexWrite is a revision that reached the index (a successful upsert).
type indexWrite struct {
	docID string
	label string
	atMs  float64
}

// ingestion is what the runs left in the index.
type ingestion struct {
	writes []indexWrite
}

// runPlans are the runs of the sample: day 0 (first revision), day 2 (second revision of two documents) and day 4
// (third revision of one, failed).
func runPlans() []runPlan {
	first := map[string]string{}
	old := map[string]float64{}
	for _, d := range corpus {
		first[d.id] = d.versions[0].label
		old[d.id] = 3 * hourMs
	}
	return []runPlan{
		{id: "kb-ingest-001", startMs: 6 * hourMs, changed: first, modified: old},
		{
			id:        "kb-ingest-002",
			startMs:   2*dayMs + 6.5*hourMs,
			changed:   map[string]string{vacation: "v2", supportIncident: "v2", devices: "v2"},
			rewritten: []string{onboarding, performanceReview},
			modified:  map[string]float64{vacation: 5 * hourMs, devices: 40 * 60_000},
			reingest:  true,
		},
		{
			id:       "kb-ingest-003",
			startMs:  4*dayMs + 7*hourMs,
			changed:  map[string]string{infoSecurity: "v3"},
			modified: map[string]float64{infoSecurity: 2 * hourMs},
			reingest: true,
			fails:    true,
		},
	}
}

// sourceAttrs identify the document and its revision on every ingestion span.
func sourceAttrs(doc corpusDoc, version docVersion) attrs {
	return attrs{
		"ctxflow.source_id":       text(doc.id),
		"ctxflow.source_title":    text(doc.title),
		"ctxflow.source_version":  text(version.label),
		"ctxflow.source_hash":     text(sourceHash(doc, version)),
		"ctxflow.embed_model":     text(embedModel),
		"ctxflow.chunker_version": text(chunkerName),
		"ctxflow.id_mode":         text(idMode(doc)),
	}
}

// idMode is how the chunks of doc get their ids.
func idMode(doc corpusDoc) string {
	if doc.randomIDs {
		return "default"
	}
	return "deterministic"
}

// writtenID is the id of a chunk as a run writes it.
func writtenID(run runPlan, doc corpusDoc, position int) string {
	if doc.randomIDs && position > 0 && run.reingest {
		return sha256Hex(fmt.Sprintf("%s:%s#%d", run.id, doc.id, position))[:32]
	}
	return chunkID(doc, position)
}

// timestamp writes a time of the fixture as RFC 3339.
func timestamp(ms float64) string {
	return time.UnixMilli(int64(ms)).UTC().Format(time.RFC3339)
}

func chunkAttrs(run runPlan, doc corpusDoc, version docVersion) attrs {
	ids := make([]string, len(version.chunks))
	hashes := make([]string, len(version.chunks))
	for i, chunk := range version.chunks {
		ids[i] = writtenID(run, doc, i)
		hashes[i] = textHash(chunk)
	}
	return attrs{
		"ctxflow.chunks.ids":         textList(ids),
		"ctxflow.chunks.text_hashes": textList(hashes),
		"ctxflow.chunks.count":       whole(len(version.chunks)),
	}
}

// pipelineAttrs tie a span to its run.
func pipelineAttrs(run runPlan) attrs {
	return attrs{
		"ctxflow.pipeline.id":   text(run.id),
		"ctxflow.pipeline.name": text(pipelineName),
	}
}

// stepInput is one step of a document, a child of the document span.
type stepInput struct {
	op      string
	startMs float64
	endMs   float64
	// attempt is 0 when the step has no attempt number.
	attempt int
	failure *failure
}

// traceLink places a span in its trace.
type traceLink struct {
	traceID      string
	parentSpanID string
}

func stepSpan(link traceLink, r *rng, run runPlan, doc corpusDoc, version docVersion, step stepInput) span {
	stepAttrs := attrs{
		"ctxflow.ingest.operation": text(step.op),
		"ctxflow.step.name":        text(step.op),
	}
	if step.attempt > 0 {
		stepAttrs["ctxflow.step.attempt"] = whole(step.attempt)
	}
	if step.op == "parse" {
		stepAttrs["ctxflow.parse.chars"] = whole(parsedChars(version))
		if before, said := run.modified[doc.id]; said {
			stepAttrs["ctxflow.source_modified_at"] = text(timestamp(run.startMs - before))
		}
	} else {
		stepAttrs = stepAttrs.plus(chunkAttrs(run, doc, version))
	}
	s := span{
		service:      ingestService,
		traceID:      link.traceID,
		spanID:       r.hex(16),
		parentSpanID: link.parentSpanID,
		name:         "ingest." + step.op,
		kind:         kindInternal,
		startMs:      step.startMs,
		endMs:        step.endMs,
		attrs:        stepAttrs.plus(sourceAttrs(doc, version)).plus(pipelineAttrs(run)),
	}
	if step.failure != nil {
		return s.failedWith(*step.failure)
	}
	return s
}

// parsedChars is the length in UTF-16 code units of the chunks joined by a space, plus the 40 of the parser header.
func parsedChars(version docVersion) int {
	total := 40
	for i, chunk := range version.chunks {
		if i > 0 {
			total++
		}
		total += len(utf16.Encode([]rune(chunk)))
	}
	return total
}

// stepClock hands out consecutive time slots.
type stepClock struct {
	now float64
}

func (c *stepClock) slot(ms float64) (from, to float64) {
	from = c.now
	c.now += ms
	return from, c.now
}

// documentSteps is the step sequence of a changed document and where it ends; a failing run retries embed and loses
// the upsert.
func documentSteps(fails bool, startMs float64) (steps []stepInput, endMs float64) {
	clock := &stepClock{now: startMs}
	steps = append(steps, step("parse", clock, 320), step("chunk", clock, 85))
	if fails {
		timeout := step("embed", clock, 5200)
		timeout.attempt = 1
		timeout.failure = &failure{"EmbeddingTimeout", "embedding service timed out after 5 s (429 rate limited)"}
		steps = append(steps, timeout)
		clock.now += 1500
		retry := step("embed", clock, 640)
		retry.attempt = 2
		lost := step("upsert", clock, 900)
		lost.attempt = 1
		lost.failure = &failure{"VectorStoreError", "vector store connection reset while writing chunks"}
		steps = append(steps, retry, lost)
	} else {
		steps = append(steps, step("embed", clock, 610), step("upsert", clock, 240))
	}
	return steps, clock.now
}

func step(op string, clock *stepClock, ms float64) stepInput {
	from, to := clock.slot(ms)
	return stepInput{op: op, startMs: from, endMs: to}
}

// documentSpans returns the spans of one document in a run, and the time it ends.
func documentSpans(run runPlan, link traceLink, r *rng, doc corpusDoc, startMs float64, index *ingestion) (spans []span, endMs float64) {
	label, changed := run.changed[doc.id]
	if slices.Contains(run.rewritten, doc.id) {
		label, changed = currentVersion(doc, index, startMs).label, true
	}
	documentID := r.hex(16)
	document := span{
		service:      ingestService,
		traceID:      link.traceID,
		spanID:       documentID,
		parentSpanID: link.parentSpanID,
		name:         "ingest.document",
		kind:         kindInternal,
		startMs:      startMs,
	}
	if !changed {
		document.endMs = startMs + 40
		document.attrs = attrs{
			"ctxflow.ingest.operation":   text("document"),
			"ctxflow.ingest.skipped":     boolValue(true),
			"ctxflow.ingest.skip_reason": text("unchanged"),
		}.plus(pipelineAttrs(run)).plus(sourceAttrs(doc, currentVersion(doc, index, startMs)))
		return []span{document}, document.endMs
	}
	version := versionOf(doc, label)
	steps, endMs := documentSteps(run.fails, startMs)
	document.endMs = endMs
	document.attrs = attrs{"ctxflow.ingest.operation": text("document")}.
		plus(pipelineAttrs(run)).plus(sourceAttrs(doc, version))
	children := make([]span, len(steps))
	for i, s := range steps {
		children[i] = stepSpan(traceLink{link.traceID, documentID}, r, run, doc, version, s)
	}
	if recordUpsert(index, doc.id, label, steps) {
		return append([]span{document}, children...), endMs
	}
	document = document.failedWithMessage("document not written to the index")
	return append([]span{document}, children...), endMs
}

// recordUpsert notes the revision in the index when its upsert succeeded, and reports whether it did.
func recordUpsert(index *ingestion, docID, label string, steps []stepInput) bool {
	for _, s := range steps {
		if s.op != "upsert" {
			continue
		}
		if s.failure != nil {
			return false
		}
		index.writes = append(index.writes, indexWrite{docID: docID, label: label, atMs: s.endMs})
		return true
	}
	return true
}

// currentVersion is the revision of doc that the index held at atMs (the first one before any write).
func currentVersion(doc corpusDoc, index *ingestion, atMs float64) docVersion {
	var last *indexWrite
	for i := range index.writes {
		if w := &index.writes[i]; w.docID == doc.id && w.atMs <= atMs {
			last = w
		}
	}
	if last == nil {
		return doc.versions[0]
	}
	return versionOf(doc, last.label)
}

// servedVersion is the revision of doc that is in the index at atMs: what a retrieval then returns.
func servedVersion(doc corpusDoc, index *ingestion, atMs float64) docVersion {
	return currentVersion(doc, index, atMs)
}

// runSpans returns the spans of one run: the run span and every document.
func runSpans(run runPlan, r *rng, index *ingestion) []span {
	traceID := r.hex(32)
	runID := r.hex(16)
	var body []span
	t := run.startMs + 200
	for _, doc := range corpus {
		spans, end := documentSpans(run, traceLink{traceID, runID}, r, doc, t, index)
		body = append(body, spans...)
		t = end + 60
	}
	root := span{
		service: ingestService,
		traceID: traceID,
		spanID:  runID,
		name:    "ingest.run",
		kind:    kindInternal,
		startMs: run.startMs,
		endMs:   t + 100,
		attrs: attrs{
			"ctxflow.ingest.operation": text("run"),
			"ctxflow.reingest":         boolValue(run.reingest),
			"ctxflow.id_mode":          text("deterministic"),
		}.plus(pipelineAttrs(run)),
	}
	if run.fails {
		root = root.failedWithMessage("1 document failed to reach the index")
	}
	return append([]span{root}, body...)
}

// ingestionSpans returns all the ingestion spans of the sample, and what reached the index.
func ingestionSpans(r *rng) ([]span, *ingestion) {
	index := &ingestion{}
	var spans []span
	for _, run := range runPlans() {
		spans = append(spans, runSpans(run, r, index)...)
	}
	return spans, index
}
