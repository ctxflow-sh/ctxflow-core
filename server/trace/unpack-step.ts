/**
 * The step and lineage part of the unpacker: what a span says about the pipeline it runs in, the step it is, the
 * artifacts the step takes and gives, and the chunks it lists. Reads only `ctxflow.*` attributes and the status of
 * the span; never the span name.
 *
 * - A **step** is a span with `ctxflow.step.name`; `step_name` comes only from it.
 * - A **lineage span** is told by `ctxflow.ingest.operation` (`run`, `document`, `parse`, `chunk`, `embed`, `upsert`,
 *   `delete`) or by `ctxflow.data.operation` of `write`, `update` or `delete` on a span that lists records. Its
 *   `step_kind` is that operation (`data-write` for the record write); a step with neither is `generic`.
 *   An ingest span is a step only if it also has `ctxflow.step.name`.
 * - A **block** is the span of a `pipeline()` block with no step: `ctxflow.pipeline.operation` is `block`. Its
 *   `step_kind` is `pipeline` (unless it also names an ingest or data operation) and its `step_attempt` is
 *   `ctxflow.pipeline.attempt`. It is not a step and not a lineage span: it names no artifacts.
 */
import type { span, spanArtifactPair, spanArtifactRef } from "../db/schema";
import { parseDeclaredOperation } from "../../shared/operation-access";
import { declaredRecords } from "./data-records";
import { boundKey, boundRef } from "./keys";
import { readStepIO } from "./step-span";
import type { ArtifactRefDraft, Attributes } from "./types";
import { attemptOf, boundName, nonEmpty } from "./values";
import {
  CHUNKER_VERSION,
  DATA_OPERATION,
  EMBED_MODEL,
  ID_MODE,
  INGEST_OPERATION,
  IngestOperation,
  PIPELINE_ID,
  PIPELINE_ATTEMPT,
  PIPELINE_NAME,
  PIPELINE_OPERATION,
  PipelineOperation,
  PIPELINE_PARENT_ID,
  SOURCE_HASH,
  SOURCE_ID,
  SOURCE_VERSION,
  STEP_NAME,
  STEP_TRUNCATED,
} from "../semconv/generated";

/** OTLP status code ERROR. */
const STATUS_ERROR = 2;

/** The step and pipeline columns of `span`. */
type StepColumns = Required<
  Pick<
    typeof span.$inferInsert,
    | "stepKind"
    | "stepName"
    | "stepAttempt"
    | "stepDerivation"
    | "stepStatus"
    | "pipelineRef"
    | "pipelineName"
    | "pipelineParentRef"
    | "stepVersionLabel"
    | "stepVersionHash"
    | "stepSourceId"
    | "stepIdMode"
    | "stepChunkerVersion"
    | "stepEmbedModel"
    | "stepTruncated"
    | "stepIgnored"
  >
>;

/** A row of `span_artifact_ref`, before the span id is known. */
export type ArtifactRefRow = Pick<
  typeof spanArtifactRef.$inferInsert,
  | "direction"
  | "position"
  | "artifactKind"
  | "artifactRef"
  | "versionLabel"
  | "versionHash"
>;

/** A row of `span_artifact_pair`, before the span id is known. */
export type ArtifactPairRow = Pick<
  typeof spanArtifactPair.$inferInsert,
  "inputPosition" | "outputPosition"
>;

/** What a step takes and gives. */
interface StepShape {
  kind: string;
  inputs: ArtifactRefDraft[];
  outputs: ArtifactRefDraft[];
  derivation: "all" | "pairs" | "explicit";
  document?: ArtifactRefDraft;
  pairs?: { input: ArtifactRefDraft; output: ArtifactRefDraft }[];
  ignored?: string[];
}

export interface Unpacked {
  columns: StepColumns;
  artifactRefs: ArtifactRefRow[];
  artifactPairs: ArtifactPairRow[];
  /** What a record write wrote: the data source, when the span wrote records. */
  record: { source: string } | undefined;
  isRecordWrite: boolean;
}

const orNull = <T>(value: T | undefined): T | null => value ?? null;

/** The members of a list attribute as they came (empty when it is not a list): positions matter. */
function listOf(a: Attributes, key: string): unknown[] {
  const value = a.json(key);
  return Array.isArray(value) ? value : [];
}

/** The document a span names by its C1 keys; its version is the label, else the hash. */
function documentOf(a: Attributes): ArtifactRefDraft | undefined {
  const sourceId = nonEmpty(a.string(SOURCE_ID));
  if (sourceId === undefined) return undefined;
  const version = nonEmpty(a.string(SOURCE_VERSION));
  const hash = nonEmpty(a.string(SOURCE_HASH));
  return {
    kind: "document",
    ref: sourceId,
    ...(version === undefined ? {} : { versionLabel: version }),
    ...(hash === undefined ? {} : { hash }),
  };
}

/** The chunks a span lists: each valid id once (the first wins), with its text hash by position. */
function chunksOf(a: Attributes): ArtifactRefDraft[] {
  const hashes = listOf(a, "ctxflow.chunks.text_hashes");
  const seen = new Set<string>();
  const refs: ArtifactRefDraft[] = [];
  listOf(a, "ctxflow.chunks.ids").forEach((id, i) => {
    if (typeof id !== "string" || id === "" || seen.has(id)) return;
    seen.add(id);
    const hash = hashes[i];
    refs.push({
      kind: "chunk",
      ref: id,
      ...(typeof hash === "string" && hash !== "" ? { hash } : {}),
    });
  });
  return refs;
}

/** What each ingest operation takes and gives. */
function ingestShape(op: string, a: Attributes): StepShape {
  const document = documentOf(a);
  const chunks = chunksOf(a);
  const none = (): Pick<StepShape, "inputs" | "outputs" | "derivation"> => ({
    inputs: [],
    outputs: [],
    derivation: "all",
  });
  switch (op) {
    case IngestOperation.PARSE:
      return {
        ...none(),
        kind: op,
        outputs: document === undefined ? [] : [document],
      };
    case IngestOperation.CHUNK:
      return {
        ...none(),
        kind: op,
        inputs: document === undefined ? [] : [document],
        outputs: chunks,
      };
    case IngestOperation.EMBED:
      return { kind: op, inputs: chunks, outputs: chunks, derivation: "pairs" };
    case IngestOperation.UPSERT:
      return {
        kind: op,
        inputs: chunks,
        outputs: chunks,
        derivation: "pairs",
        ...(document === undefined ? {} : { document }),
      };
    case IngestOperation.DELETE:
      return {
        ...none(),
        kind: op,
        inputs:
          chunks.length > 0 || document === undefined ? chunks : [document],
      };
    default:
      return { ...none(), kind: op };
  }
}

/** The records a span wrote, as outputs. */
function writeShape(
  declared: NonNullable<ReturnType<typeof declaredRecords>>,
): StepShape {
  return {
    kind: "data-write",
    inputs: [],
    outputs: declared.records.map((r) => ({
      kind: "record",
      ref: `${declared.source}/${r.id}`,
      ...(r.version === undefined ? {} : { versionLabel: r.version }),
    })),
    derivation: "all",
  };
}

/** The artifacts of one side of a step, one row per element at the place the span declared. */
const refRows = (
  direction: "input" | "output",
  refs: readonly ArtifactRefDraft[],
): ArtifactRefRow[] =>
  refs.map((r, i) => {
    const b = boundRef(r);
    return {
      direction,
      position: r.slot ?? i,
      artifactKind: b.kind,
      artifactRef: b.ref,
      versionLabel: orNull(b.versionLabel),
      versionHash: orNull(b.hash),
    };
  });

/** The pipeline run the span names: none without an id; a parent that is the run itself is no parent. */
function pipelineOf(a: Attributes): {
  pipelineRef: string | null;
  pipelineName: string | null;
  pipelineParentRef: string | null;
} {
  const ref = nonEmpty(a.string(PIPELINE_ID));
  if (ref === undefined) {
    return { pipelineRef: null, pipelineName: null, pipelineParentRef: null };
  }
  const name = nonEmpty(a.string(PIPELINE_NAME));
  const parent = nonEmpty(a.string(PIPELINE_PARENT_ID));
  return {
    pipelineRef: boundKey(ref),
    pipelineName: name === undefined ? null : boundName(name),
    pipelineParentRef:
      parent === undefined || parent === ref ? null : boundKey(parent),
  };
}

/** `step_kind` of the span of a pipeline block. */
export const BLOCK_KIND = "pipeline";

/** `ctxflow.data.operation` that marks a write. */
const WRITES: ReadonlySet<string> = new Set(["write", "update", "delete"]);

/** The shape of a step span that declares its own inputs and outputs. */
function genericShape(a: Attributes): StepShape {
  const io = readStepIO(a);
  return {
    kind: "generic",
    inputs: io.inputs,
    outputs: io.outputs,
    derivation: io.derivation,
    pairs: io.pairs,
    ignored: io.ignored,
  };
}

/** The artifact rows of a shape: its inputs, its outputs and the document the C1 keys of an upsert name (the unobserved link). */
function refRowsOfShape(shape: StepShape): ArtifactRefRow[] {
  const rows: ArtifactRefRow[] = [
    ...refRows("input", shape.inputs),
    ...refRows("output", shape.outputs),
  ];
  if (shape.document !== undefined) {
    const b = boundRef(shape.document);
    rows.push({
      direction: "document",
      position: 0,
      artifactKind: b.kind,
      artifactRef: b.ref,
      versionLabel: orNull(b.versionLabel),
      versionHash: orNull(b.hash),
    });
  }
  return rows;
}

/** The pairs of an explicit derivation, at the places of their two ends; a repeated pair is one row. */
function pairRowsOf(shape: StepShape | undefined): ArtifactPairRow[] {
  const pairs = new Map<string, ArtifactPairRow>();
  for (const { input: from, output: to } of shape?.pairs ?? []) {
    if (from.slot === undefined || to.slot === undefined) continue;
    pairs.set(`${from.slot}:${to.slot}`, {
      inputPosition: from.slot,
      outputPosition: to.slot,
    });
  }
  return [...pairs.values()];
}

/** The `step_kind`: the operation of a lineage span or `generic`, else `pipeline` for a block. */
function kindOf(shape: StepShape | undefined, isBlock: boolean): string | null {
  if (shape !== undefined) return shape.kind;
  return isBlock ? BLOCK_KIND : null;
}

/** Whether the span is a pipeline block, and its attempt: `ctxflow.pipeline.attempt` for a block, else `ctxflow.step.attempt`. */
function blockOrStepAttempt(a: Attributes): {
  isBlock: boolean;
  attempt?: number;
  ignored: string[];
} {
  const isBlock = a.string(PIPELINE_OPERATION) === PipelineOperation.BLOCK;
  return {
    isBlock,
    ...attemptOf(a, isBlock ? PIPELINE_ATTEMPT : undefined),
  };
}

/**
 * The step, pipeline and lineage columns of a span, with its artifact rows. `statusCode` is the OTLP status of the span.
 */
export function unpackStep(a: Attributes, statusCode: number): Unpacked {
  const stepName = nonEmpty(a.string(STEP_NAME));
  const op = nonEmpty(a.string(INGEST_OPERATION));
  const ingestOp =
    op !== undefined && Object.values<string>(IngestOperation).includes(op)
      ? op
      : undefined;
  const records = declaredRecords(a);
  const declaredOp = parseDeclaredOperation(nonEmpty(a.string(DATA_OPERATION)));
  const isRecordWrite =
    records !== null && declaredOp !== undefined && WRITES.has(declaredOp);
  const failed = statusCode === STATUS_ERROR;
  const { isBlock, attempt, ignored: attemptIgnored } = blockOrStepAttempt(a);

  let shape: StepShape | undefined;
  if (ingestOp !== undefined) shape = ingestShape(ingestOp, a);
  else if (isRecordWrite) shape = writeShape(records);
  else if (stepName !== undefined) shape = genericShape(a);
  const ignored = [...attemptIgnored, ...(shape?.ignored ?? [])];
  const isStep = shape !== undefined;
  const artifactRefs = shape === undefined ? [] : refRowsOfShape(shape);
  const pairs = pairRowsOf(shape);
  let stepStatus: "failed" | "ok" | null = null;
  if (isStep) stepStatus = failed ? "failed" : "ok";
  // The C1 keys are the step's own only when the span is a step or a lineage span.
  const own = (key: string): string | null => (isStep ? text(a, key) : null);
  return {
    columns: {
      stepKind: kindOf(shape, isBlock),
      stepName: stepName === undefined ? null : boundName(stepName),
      stepAttempt: orNull(attempt),
      stepDerivation: orNull(shape?.derivation),
      stepStatus,
      ...pipelineOf(a),
      stepVersionLabel: own(SOURCE_VERSION),
      stepVersionHash: own(SOURCE_HASH),
      // As declared (raw): a reader bounds it where it joins other tables.
      stepSourceId: own(SOURCE_ID),
      stepIdMode: own(ID_MODE),
      stepChunkerVersion: own(CHUNKER_VERSION),
      stepEmbedModel: own(EMBED_MODEL),
      stepTruncated: isStep ? a.bool(STEP_TRUNCATED) === true : null,
      stepIgnored: ignored.length === 0 ? null : ignored,
    },
    artifactRefs,
    artifactPairs: pairs,
    record:
      isRecordWrite && !failed && records !== null
        ? { source: records.source }
        : undefined,
    isRecordWrite,
  };
}

function text(a: Attributes, key: string): string | null {
  return orNull(nonEmpty(a.string(key)));
}
