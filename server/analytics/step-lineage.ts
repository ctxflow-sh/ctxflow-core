/**
 * Lineage of the steps of a pipeline, rebuilt at read from `span` and its child tables
 * (`span_artifact_ref`, `span_artifact_pair`). Nothing is stored: a step is the latest version of a
 * span that names inputs or outputs, an edge is a pair (input, output) of one step, a version is
 * `(kind, ref, versionKey)`. The functions after the loaders are pure: they work on the steps of
 * one run (or of the few runs of a page), already narrowed by the caller.
 */
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import type { ArtifactCount } from "#shared/pipelines";
import type { LedgerContext } from "../ledger";
import {
  CHUNKER_VERSION,
  EMBED_MODEL,
  ID_MODE,
  SOURCE_HASH,
  SOURCE_ID,
  SOURCE_VERSION,
} from "../semconv/generated";
import { latestVersionOf } from "../trace/sql";
import type { TenantTx } from "../utils/tenant";

/** `<alias>.tenant_id = ... and project_id = ... and environment_id = ...`: the chain key of a table of the statement. */
export function chainSql(alias: string, chain: LedgerContext): SQL {
  const a = sql.raw(alias);
  return sql`${a}.tenant_id = ${chain.tenantId} and ${a}.project_id = ${chain.projectId} and ${a}.environment_id = ${chain.environmentId}`;
}

/** SQL of a time column as ISO 8601 text with milliseconds, UTC (`column` is a fixed name of the statement, never input). */
export const ISO = (column: string) =>
  sql.raw(
    `to_char(${column} at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')`,
  );

/** `(a, b, c)` of bound values, for an `in` list. */
export function inList(values: readonly (string | number)[]): SQL {
  return sql`(${sql.join(
    values.map((v) => sql`${v}`),
    sql`, `,
  )})`;
}

/**
 * A pipeline step: `step_name` is set only on real steps (`ctxflow.step.name`). Lineage spans
 * (`ingest.*`, `data.write`) have `step_name` null and are recognised by `step_kind`. Unqualified
 * columns: use it where `span` is the only table in scope.
 */
export const STEP_SQL = sql`(step_name is not null)`;

/**
 * `v:<label>` when the span gave a label, else `h:<hash>`, else `''` (a version that cannot be told
 * apart: it stands for every version of the artifact).
 */
export function versionKeyOf(
  label: string | null,
  hash: string | null,
): string {
  if (label !== null) return `v:${label}`;
  return hash === null ? "" : `h:${hash}`;
}

/** An artifact version a step names. */
export interface VersionRef {
  kind: string;
  ref: string;
  versionKey: string;
  versionLabel: string | null;
}

/** A named artifact of a step: its place in the list the span declared and its version. */
interface StepArtifact extends VersionRef {
  position: number;
}

/** What a step span declares: the lists and the derivation. */
export interface StepArtifacts {
  inputs: StepArtifact[];
  outputs: StepArtifact[];
  /** The document an `ingest.upsert` names by its C1 keys (`direction = 'document'`). */
  documents: StepArtifact[];
  /** Explicit pairs, as positions of `inputs` and `outputs`. */
  pairs: { input: number; output: number }[];
}

const refRows = z.array(
  z.object({
    span_id: z.coerce.number(),
    direction: z.enum(["input", "output", "document"]),
    position: z.number(),
    artifact_kind: z.string(),
    artifact_ref: z.string(),
    version_label: z.string().nullable(),
    version_hash: z.string().nullable(),
  }),
);
const pairRows = z.array(
  z.object({
    span_id: z.coerce.number(),
    input_position: z.number(),
    output_position: z.number(),
  }),
);

/** The artifacts named by the span rows `rowIds` (`span.id`), by row id. One read of each child table, by span id. */
export async function loadStepArtifacts(
  tx: TenantTx,
  chain: LedgerContext,
  rowIds: readonly number[],
): Promise<Map<number, StepArtifacts>> {
  const out = new Map<number, StepArtifacts>();
  if (rowIds.length === 0) return out;
  const ids = inList(rowIds);
  const [refs, pairs] = await Promise.all([
    tx.execute(sql`
      select r.span_id, r.direction, r.position, r.artifact_kind, r.artifact_ref, r.version_label, r.version_hash
      from span_artifact_ref r
      where ${chainSql("r", chain)} and r.span_id in ${ids}
      order by r.span_id, r.direction, r.position`),
    tx.execute(sql`
      select p.span_id, p.input_position, p.output_position
      from span_artifact_pair p
      where ${chainSql("p", chain)} and p.span_id in ${ids}`),
  ]);
  const of = (id: number): StepArtifacts => {
    const known = out.get(id) ?? {
      inputs: [],
      outputs: [],
      documents: [],
      pairs: [],
    };
    out.set(id, known);
    return known;
  };
  for (const r of refRows.parse(refs)) {
    const known = of(r.span_id);
    let side = known.documents;
    if (r.direction === "input") side = known.inputs;
    else if (r.direction === "output") side = known.outputs;
    side.push({
      position: r.position,
      kind: r.artifact_kind,
      ref: r.artifact_ref,
      versionKey: versionKeyOf(r.version_label, r.version_hash),
      versionLabel: r.version_label,
    });
  }
  for (const p of pairRows.parse(pairs)) {
    of(p.span_id).pairs.push({
      input: p.input_position,
      output: p.output_position,
    });
  }
  return out;
}

/** The columns of a step that the lineage rules read (a latest span version). */
export interface LineageStep {
  /** `span.id` of the latest version: the key of its child rows. */
  rowId: number;
  traceId: string;
  spanId: string;
  name: string;
  /** `step_name`, else the span name. */
  stepName: string;
  status: "ok" | "failed";
  attempt: number | null;
  startedAt: string | null;
  endedAt: string | null;
  derivation: "all" | "pairs" | "explicit" | null;
  /** `parse`, `chunk`, `embed`, `upsert`, `delete`, `data-write`, `run`, `document`, `generic` or null. */
  kind: string | null;
  pipelineRef: string | null;
}

/** `ingest.*` and `data.write` steps declare what they wrote, so a failed one gives no outputs. */
const WRITER_KINDS: ReadonlySet<string> = new Set([
  "parse",
  "chunk",
  "embed",
  "upsert",
  "delete",
  "data-write",
]);

/** One edge of a step: `input -> step`, `step -> output` or a pair; `matched` when a side is a plain value. */
export interface StepEdge {
  input?: VersionRef;
  output?: VersionRef;
  link: "declared" | "matched";
}

const linkOf = (input?: VersionRef, output?: VersionRef): StepEdge["link"] =>
  input?.kind === "" || output?.kind === "" ? "matched" : "declared";

/** The (input, output) pairs a step derives, by position (`pairs`) or as declared (`explicit`). */
function derivedPairs(
  step: LineageStep,
  a: StepArtifacts,
  outputs: readonly StepArtifact[],
): { input: StepArtifact; output: StepArtifact }[] {
  const pairs: { input: StepArtifact; output: StepArtifact }[] = [];
  if (step.derivation === "pairs") {
    for (const output of outputs) {
      const input = a.inputs.find((i) => i.position === output.position);
      if (input !== undefined) pairs.push({ input, output });
    }
  } else if (step.derivation === "explicit") {
    for (const p of a.pairs) {
      const input = a.inputs.find((i) => i.position === p.input);
      const output = outputs.find((o) => o.position === p.output);
      if (input !== undefined && output !== undefined) {
        pairs.push({ input, output });
      }
    }
  }
  return pairs;
}

/**
 * The edges of one step: always `input -> step` and `step -> output`, plus a pair when the step
 * derives by pairs (positional: the output at a position derives from the input at the same one) or
 * explicitly. A failed writer keeps its inputs and drops its outputs and pairs; a failed generic
 * step keeps what it declared.
 */
export function stepEdges(step: LineageStep, a: StepArtifacts): StepEdge[] {
  const dropOutputs =
    step.status === "failed" && WRITER_KINDS.has(step.kind ?? "");
  const outputs = dropOutputs ? [] : a.outputs;
  const pairs = dropOutputs ? [] : derivedPairs(step, a, outputs);
  return [
    ...a.inputs.map((input): StepEdge => ({ input, link: linkOf(input) })),
    ...outputs.map((output): StepEdge => ({
      output,
      link: linkOf(undefined, output),
    })),
    ...pairs.map(({ input, output }): StepEdge => ({
      input,
      output,
      link: linkOf(input, output),
    })),
  ];
}

const identity = (v: VersionRef): string =>
  `${v.kind}\0${v.ref}\0${v.versionKey}`;

/** The inputs of a step as a sorted set of version identities, for the retry rule. */
function inputSet(a: StepArtifacts | undefined): string {
  return [...new Set((a?.inputs ?? []).map(identity))].sort().join("\n");
}

/** `later` is a later attempt of `step`: a greater `attempt`, or both without one and a later start. */
function laterAttempt(step: LineageStep, later: LineageStep): boolean {
  if (step.attempt !== null) {
    return later.attempt !== null && later.attempt > step.attempt;
  }
  return (
    later.attempt === null &&
    step.startedAt !== null &&
    later.startedAt !== null &&
    later.startedAt > step.startedAt
  );
}

/**
 * The failed steps that a later attempt took over: same pipeline and step name, the same set of
 * input versions, and a later attempt. `steps` are the steps of the runs read; `artifacts` must hold
 * the failed steps and their candidates (see `candidatesOf`).
 */
export function supersededSteps(
  steps: readonly LineageStep[],
  artifacts: ReadonlyMap<number, StepArtifacts>,
): Set<number> {
  const out = new Set<number>();
  for (const step of steps) {
    if (step.status !== "failed" || step.pipelineRef === null) continue;
    const mine = inputSet(artifacts.get(step.rowId));
    const taken = steps.some(
      (other) =>
        other.rowId !== step.rowId &&
        other.pipelineRef === step.pipelineRef &&
        other.stepName === step.stepName &&
        laterAttempt(step, other) &&
        inputSet(artifacts.get(other.rowId)) === mine,
    );
    if (taken) out.add(step.rowId);
  }
  return out;
}

/** The columns of a carrier that the run-root rule reads. */
type RootCarrier = Pick<
  StepRow,
  | "trace_id"
  | "span_id"
  | "parent_span_id"
  | "is_step"
  | "status"
  | "started_text"
>;

/**
 * The failed run spans of one run that no later attempt took over. A run span is a carrier that is
 * not a step and whose parent is not a carrier of the same run in its trace (the span of the
 * `pipeline` block: a handled error of a span inside it is not a failure of the run). The run id may
 * be reused by a later attempt: a failed run span is taken over by a run span of the same run that
 * started later. `carriers` are all the carriers of the one run.
 */
export function failedRunSpans<T extends RootCarrier>(
  carriers: readonly T[],
): T[] {
  const ids = new Set(carriers.map((c) => `${c.trace_id}\0${c.span_id}`));
  const roots = carriers.filter(
    (c) =>
      !c.is_step &&
      (c.parent_span_id === null ||
        !ids.has(`${c.trace_id}\0${c.parent_span_id}`)),
  );
  return roots.filter(
    (r) =>
      r.status === "error" &&
      !roots.some(
        (o) =>
          o !== r &&
          o.started_text !== null &&
          r.started_text !== null &&
          o.started_text > r.started_text,
      ),
  );
}

/** The steps whose artifacts the retry and omission rules need: each failed step and the steps of its name in its run. */
export function candidatesOf(steps: readonly LineageStep[]): number[] {
  const failed = new Set(
    steps
      .filter((s) => s.status === "failed")
      .map((s) => `${s.pipelineRef ?? ""}\0${s.stepName}`),
  );
  return steps
    .filter((s) => failed.has(`${s.pipelineRef ?? ""}\0${s.stepName}`))
    .map((s) => s.rowId);
}

/** An input of a failed step that no later attempt took: the artifact and its version. */
export interface NotThrough {
  kind: string;
  ref: string;
  versionKey: string;
  versionLabel: string | null;
}

/**
 * The inputs each failed step (not taken over by a retry) did not get through, by step row id: an
 * input with no pair that derives an output from it, which no later `ok` step of the same name and
 * pipeline took as input.
 */
export function notThroughOf(
  steps: readonly LineageStep[],
  artifacts: ReadonlyMap<number, StepArtifacts>,
  superseded: ReadonlySet<number>,
): Map<number, NotThrough[]> {
  const out = new Map<number, NotThrough[]>();
  for (const f of steps) {
    if (f.status !== "failed" || superseded.has(f.rowId)) continue;
    const a = artifacts.get(f.rowId);
    if (a === undefined) continue;
    const paired = new Set(
      stepEdges(f, a)
        .filter((e) => e.input !== undefined && e.output !== undefined)
        .map((e) => identity(e.input!)),
    );
    const later = steps.filter(
      (s) =>
        s.status === "ok" &&
        s.stepName === f.stepName &&
        s.pipelineRef === f.pipelineRef &&
        s.startedAt !== null &&
        f.startedAt !== null &&
        s.startedAt > f.startedAt,
    );
    const taken = new Set(
      later.flatMap((s) =>
        (artifacts.get(s.rowId)?.inputs ?? []).map(identity),
      ),
    );
    const seen = new Set<string>();
    const found: NotThrough[] = [];
    for (const input of a.inputs) {
      const key = identity(input);
      if (paired.has(key) || taken.has(key) || seen.has(key)) continue;
      seen.add(key);
      found.push({
        kind: input.kind,
        ref: input.ref,
        versionKey: input.versionKey,
        versionLabel: input.versionLabel,
      });
    }
    if (found.length > 0) out.set(f.rowId, found);
  }
  return out;
}

/** Order of two texts by code unit. */
function compareText(x: string, y: string): number {
  if (x === y) return 0;
  return x < y ? -1 : 1;
}

/** Counts of artifacts by kind on each side of a step, and the inputs it dropped by an explicit derivation. */
export function edgeFacts(
  step: LineageStep,
  a: StepArtifacts | undefined,
): { inputs: ArtifactCount[]; outputs: ArtifactCount[]; discarded: number } {
  if (a === undefined) return { inputs: [], outputs: [], discarded: 0 };
  const count = (list: readonly StepArtifact[]): ArtifactCount[] => {
    const by = new Map<string, number>();
    for (const x of list) by.set(x.kind, (by.get(x.kind) ?? 0) + 1);
    return [...by.entries()]
      .sort(([x], [y]) => compareText(x, y))
      .map(([kind, n]) => ({ kind, count: n }));
  };
  const outputs =
    step.status === "failed" && WRITER_KINDS.has(step.kind ?? "")
      ? []
      : a.outputs;
  const pairs = stepEdges(step, a).filter(
    (e) => e.input !== undefined && e.output !== undefined,
  );
  const paired = new Set(pairs.map((e) => identity(e.input!)));
  const covered = new Set(pairs.map((e) => identity(e.output!)));
  // Inputs are dropped only when the step derives every output from some input and some input has no output.
  const everyOutputDerived =
    pairs.length > 0 && outputs.every((o) => covered.has(identity(o)));
  const discarded = everyOutputDerived
    ? new Set(a.inputs.map(identity).filter((i) => !paired.has(i))).size
    : 0;
  return { inputs: count(a.inputs), outputs: count(outputs), discarded };
}

/** The declared keys of a step that its columns keep, as text (the contract carries text only). */
export function declaredOfStep(row: {
  step_source_id: string | null;
  step_version_label: string | null;
  step_version_hash: string | null;
  step_chunker_version: string | null;
  step_embed_model: string | null;
  step_id_mode: string | null;
}): Record<string, string> {
  const pairs: [string, string | null][] = [
    [SOURCE_ID, row.step_source_id],
    [SOURCE_VERSION, row.step_version_label],
    [SOURCE_HASH, row.step_version_hash],
    [CHUNKER_VERSION, row.step_chunker_version],
    [EMBED_MODEL, row.step_embed_model],
    [ID_MODE, row.step_id_mode],
  ];
  return Object.fromEntries(
    pairs.flatMap(([key, value]) => (value === null ? [] : [[key, value]])),
  );
}

/** Columns every read of step rows selects from a `latestVersionOf` source (alias `n`). */
const STEP_COLUMNS = sql`n.id, n.trace_id, n.span_id, n.span_ref, n.trace_ref, n.parent_span_id, n.name, n.service_name,
  n.status, coalesce(n.step_name, n.name) as step_name, n.step_attempt, n.step_kind, n.step_derivation,
  n.pipeline_ref, n.pipeline_name, n.pipeline_parent_ref, n.started_at::text as started_text, n.ended_at::text as ended_text,
  ${ISO("n.started_at")} as started_iso, ${ISO("n.ended_at")} as ended_iso,
  n.step_source_id, n.step_version_label, n.step_version_hash, n.step_chunker_version, n.step_embed_model, n.step_id_mode,
  n.step_name is not null as is_step`;

/** The latest versions of the spans of `where` (a condition on `span`), as step rows. Narrow first: `where` must use an index. */
export function stepRowsOf(chain: LedgerContext, where: SQL): SQL {
  return latestVersionOf(
    sql`select * from span where ${chainSql("span", chain)} and ${where}`,
    STEP_COLUMNS,
  );
}

/** A row `stepRowsOf` selects, as validated data. */
export const stepRow = z.object({
  id: z.coerce.number(),
  trace_id: z.string(),
  span_id: z.string(),
  span_ref: z.string(),
  trace_ref: z.string(),
  parent_span_id: z.string().nullable(),
  name: z.string(),
  service_name: z.string().nullable(),
  status: z.string(),
  step_name: z.string(),
  step_attempt: z.number().nullable(),
  step_kind: z.string().nullable(),
  step_derivation: z.enum(["all", "pairs", "explicit"]).nullable(),
  pipeline_ref: z.string().nullable(),
  pipeline_name: z.string().nullable(),
  pipeline_parent_ref: z.string().nullable(),
  started_text: z.string().nullable(),
  ended_text: z.string().nullable(),
  started_iso: z.string().nullable(),
  ended_iso: z.string().nullable(),
  step_source_id: z.string().nullable(),
  step_version_label: z.string().nullable(),
  step_version_hash: z.string().nullable(),
  step_chunker_version: z.string().nullable(),
  step_embed_model: z.string().nullable(),
  step_id_mode: z.string().nullable(),
  is_step: z.boolean(),
});
export type StepRow = z.infer<typeof stepRow>;

/** A step row as the lineage rules read it. */
export function lineageStepOf(r: StepRow): LineageStep {
  return {
    rowId: r.id,
    traceId: r.trace_id,
    spanId: r.span_id,
    name: r.name,
    stepName: r.step_name,
    status: r.status === "error" ? "failed" : "ok",
    attempt: r.step_attempt,
    startedAt: r.started_text,
    endedAt: r.ended_text,
    derivation: r.step_derivation,
    kind: r.step_kind,
    pipelineRef: r.pipeline_ref,
  };
}
