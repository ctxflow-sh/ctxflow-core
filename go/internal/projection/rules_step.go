package projection

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/operationaccess"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/semconv"
)

// The step and lineage part of the unpacker: what a span says about the pipeline it runs in, the step it is, the
// artifacts the step takes and gives, and the chunks it lists. Reads only `ctxflow.*` attributes and the status of the
// span; never the span name. A step is a span with `ctxflow.step.name`. A lineage span is told by
// `ctxflow.ingest.operation` or by `ctxflow.data.operation` of write, update or delete on a span that lists records;
// its `step_kind` is that operation (`data-write` for the record write); a step with neither is `generic`.

// stepStatusError is the OTLP status code ERROR.
const statusCodeError = 2

// stepColumns are the step and pipeline columns of `span`.
type stepColumns struct {
	StepKind          *string  `json:"step_kind"`
	StepName          *string  `json:"step_name"`
	StepAttempt       *int32   `json:"step_attempt"`
	StepDerivation    *string  `json:"step_derivation"`
	StepStatus        *string  `json:"step_status"`
	PipelineRef       *string  `json:"pipeline_ref"`
	PipelineName      *string  `json:"pipeline_name"`
	PipelineParentRef *string  `json:"pipeline_parent_ref"`
	StepVersionLabel  *string  `json:"step_version_label"`
	StepVersionHash   *string  `json:"step_version_hash"`
	StepSourceID      *string  `json:"step_source_id"`
	StepIDMode        *string  `json:"step_id_mode"`
	StepChunkerVer    *string  `json:"step_chunker_version"`
	StepEmbedModel    *string  `json:"step_embed_model"`
	StepTruncated     *bool    `json:"step_truncated"`
	StepIgnored       []string `json:"step_ignored"`
	// StepSourceModifiedAt is when the source document of a parse step changed, as the application declared it.
	StepSourceModifiedAt *string `json:"step_source_modified_at"`
}

// artifactRefRow is a row of `span_artifact_ref`, before the span id is known.
type artifactRefRow struct {
	SpanID       int64   `json:"span_id"`
	Direction    string  `json:"direction"`
	Position     int     `json:"position"`
	ArtifactKind string  `json:"artifact_kind"`
	ArtifactRef  string  `json:"artifact_ref"`
	VersionLabel *string `json:"version_label"`
	VersionHash  *string `json:"version_hash"`
}

// artifactPairRow is a row of `span_artifact_pair`, before the span id is known.
type artifactPairRow struct {
	SpanID         int64 `json:"span_id"`
	InputPosition  int   `json:"input_position"`
	OutputPosition int   `json:"output_position"`
}

// stepShape is what a step takes and gives.
type stepShape struct {
	kind       string
	inputs     []artifactRef
	outputs    []artifactRef
	derivation string
	document   *artifactRef
	pairs      []artifactPair
	ignored    []string
}

// stepUnpacked is the result of unpackStep.
type stepUnpacked struct {
	columns       stepColumns
	artifactRefs  []artifactRefRow
	artifactPairs []artifactPairRow
	// record is the data source of the records a record write wrote; nil when the span wrote none.
	record        *string
	isRecordWrite bool
}

// documentOf is the document a span names by its source identity keys; its version is the label, else the hash.
func documentOf(a *Attributes) *artifactRef {
	sourceID, ok := a.text(semconv.SourceID)
	if !ok {
		return nil
	}
	return &artifactRef{Kind: "document", Ref: sourceID, VersionLabel: a.textPtr(semconv.SourceVersion), Hash: a.textPtr(semconv.SourceHash), Slot: -1}
}

// stepChunks are the chunks a span lists: each valid id once (the first wins), with its text hash by position.
func stepChunks(a *Attributes) []artifactRef {
	hashes, _ := jsonList(a, "ctxflow.chunks.text_hashes")
	ids, _ := jsonList(a, "ctxflow.chunks.ids")
	seen := map[string]struct{}{}
	var refs []artifactRef
	for i, raw := range ids {
		id, ok := raw.(string)
		if _, dup := seen[id]; !ok || id == "" || dup {
			continue
		}
		seen[id] = struct{}{}
		ref := artifactRef{Kind: "chunk", Ref: id, Slot: -1}
		if i < len(hashes) {
			if hash, ok := hashes[i].(string); ok && hash != "" {
				ref.Hash = &hash
			}
		}
		refs = append(refs, ref)
	}
	return refs
}

// ingestShape is what each ingest operation takes and gives.
func ingestShape(op string, a *Attributes) stepShape {
	document := documentOf(a)
	chunks := stepChunks(a)
	shape := stepShape{kind: op, derivation: "all"}
	var documents []artifactRef
	if document != nil {
		documents = []artifactRef{*document}
	}
	switch op {
	case semconv.IngestOperationParse:
		shape.outputs = documents
	case semconv.IngestOperationChunk:
		shape.inputs, shape.outputs = documents, chunks
	case semconv.IngestOperationEmbed:
		shape.inputs, shape.outputs, shape.derivation = chunks, chunks, "pairs"
	case semconv.IngestOperationUpsert:
		shape.inputs, shape.outputs, shape.derivation, shape.document = chunks, chunks, "pairs", document
	case semconv.IngestOperationDelete:
		shape.inputs = chunks
		if len(chunks) == 0 && document != nil {
			shape.inputs = documents
		}
	}
	return shape
}

// writeShape is the records a span wrote, as outputs.
func writeShape(d *declared) stepShape {
	shape := stepShape{kind: "data-write", derivation: "all"}
	for _, r := range d.records {
		shape.outputs = append(shape.outputs, artifactRef{Kind: "record", Ref: d.source + "/" + r.id, VersionLabel: r.version, Slot: -1})
	}
	return shape
}

// refRows are the artifacts of one side of a step, one row per element at the place the span declared.
func refRows(direction string, refs []artifactRef) []artifactRefRow {
	rows := make([]artifactRefRow, 0, len(refs))
	for i, r := range refs {
		b := boundRef(r)
		position := i
		if r.Slot >= 0 {
			position = r.Slot
		}
		rows = append(rows, artifactRefRow{
			Direction: direction, Position: position, ArtifactKind: b.Kind, ArtifactRef: b.Ref,
			VersionLabel: b.VersionLabel, VersionHash: b.Hash,
		})
	}
	return rows
}

// pipelineOf is the pipeline run the span names: none without an id; a parent that is the run itself is no parent.
func pipelineOf(a *Attributes) (ref, name, parent *string) {
	id, ok := a.text(semconv.PipelineID)
	if !ok {
		return nil, nil, nil
	}
	ref = new(wire.BoundKey(id))
	if n, ok := a.text(semconv.PipelineName); ok {
		name = new(boundName(n))
	}
	if p, ok := a.text(semconv.PipelineParentID); ok && p != id {
		parent = new(wire.BoundKey(p))
	}
	return ref, name, parent
}

// refRowsOfShape are the artifact rows of a shape: its inputs, its outputs and the document the source identity keys of an upsert
// name (the unobserved link).
func refRowsOfShape(shape stepShape) []artifactRefRow {
	rows := append(refRows("input", shape.inputs), refRows("output", shape.outputs)...)
	if shape.document != nil {
		b := boundRef(*shape.document)
		rows = append(rows, artifactRefRow{
			Direction: "document", ArtifactKind: b.Kind, ArtifactRef: b.Ref, VersionLabel: b.VersionLabel, VersionHash: b.Hash,
		})
	}
	return rows
}

// pairRowsOf are the pairs of an explicit derivation, at the places of their two ends; a repeated pair is one row.
func pairRowsOf(pairs []artifactPair) []artifactPairRow {
	seen := map[[2]int]struct{}{}
	var rows []artifactPairRow
	for _, p := range pairs {
		if p.input.Slot < 0 || p.output.Slot < 0 {
			continue
		}
		key := [2]int{p.input.Slot, p.output.Slot}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		rows = append(rows, artifactPairRow{InputPosition: p.input.Slot, OutputPosition: p.output.Slot})
	}
	return rows
}

func isWriteOperation(op string) bool { return op == "write" || op == "update" || op == "delete" }

func isIngestOperation(op string) bool {
	switch op {
	case semconv.IngestOperationRun, semconv.IngestOperationDocument, semconv.IngestOperationParse,
		semconv.IngestOperationChunk, semconv.IngestOperationEmbed, semconv.IngestOperationUpsert,
		semconv.IngestOperationDelete:
		return true
	}
	return false
}

// unpackStep is the step, pipeline and lineage columns of a span, with its artifact rows. statusCode is the OTLP
// status of the span.
func unpackStep(a *Attributes, statusCode int) stepUnpacked {
	stepName, hasStepName := a.text(semconv.StepName)
	op, hasOp := a.text(semconv.IngestOperation)
	records := declaredRecords(a)
	declaredOp := operationaccess.ParseDeclaredOperation(a.textValue(semconv.DataOperation))
	isRecordWrite := records != nil && isWriteOperation(declaredOp)
	failed := statusCode == statusCodeError
	attempt, hasAttempt, attemptIgnored := attemptOf(a)

	var shape *stepShape
	switch {
	case hasOp && isIngestOperation(op):
		s := ingestShape(op, a)
		shape = &s
	case isRecordWrite:
		s := writeShape(records)
		shape = &s
	case hasStepName:
		io := readStepIO(a)
		shape = &stepShape{kind: "generic", inputs: io.inputs, outputs: io.outputs, derivation: io.derivation, pairs: io.pairs, ignored: io.ignored}
	}
	ignored := attemptIgnored
	if shape != nil {
		ignored = append(ignored, shape.ignored...)
	}
	isStep := shape != nil
	out := stepUnpacked{isRecordWrite: isRecordWrite}
	c := &out.columns
	if isStep {
		c.StepKind = &shape.kind
		c.StepDerivation = &shape.derivation
		out.artifactRefs = refRowsOfShape(*shape)
		out.artifactPairs = pairRowsOf(shape.pairs)
		c.StepStatus = new("ok")
		if failed {
			c.StepStatus = new("failed")
		}
		// The source identity keys are the step's own only when the span is a step or a lineage span.
		c.StepVersionLabel = a.textPtr(semconv.SourceVersion)
		c.StepVersionHash = a.textPtr(semconv.SourceHash)
		// As declared (raw): a reader bounds it where it joins other tables.
		c.StepSourceID = a.textPtr(semconv.SourceID)
		c.StepIDMode = a.textPtr(semconv.IDMode)
		c.StepChunkerVer = a.textPtr(semconv.ChunkerVersion)
		c.StepEmbedModel = a.textPtr(semconv.EmbedModel)
		truncated := a.boolean(semconv.StepTruncated)
		c.StepTruncated = &truncated
		if op == semconv.IngestOperationParse {
			c.StepSourceModifiedAt = strictTime(a, semconv.SourceModifiedAt)
		}
	}
	if hasStepName {
		c.StepName = new(boundName(stepName))
	}
	if hasAttempt {
		c.StepAttempt = new(attempt)
	}
	c.PipelineRef, c.PipelineName, c.PipelineParentRef = pipelineOf(a)
	if len(ignored) > 0 {
		c.StepIgnored = ignored
	}
	if isRecordWrite && !failed {
		out.record = &records.source
	}
	return out
}
