/**
 * Provenance graph of the data side (ADR-019, 7-1, 7-2b): from the steps of the touched traces, the
 * artifacts, their versions, the pipeline runs and the edges between versions. Pure, one place for the identity of
 * a version (`versionKeyOf`) and for the edges of a step, so the store and later specs share them.
 *
 * Identity is `(kind, ref)`, a version is its label, else its hash, else unknown (`''`): two spans
 * that name the same `(kind, ref, version)` point at the same version row, in whatever trace they
 * are, which is the join between traces. Steps and edges depend only on their own trace; artifacts
 * and versions are folded by rules that do not depend on the order (union, smallest hash), so an
 * incremental run and a rebuild give the same rows (P6).
 */
import type { ArtifactRefDraft, Provenance, StepDraft } from "../trace/types";

/** `v:<label>` if there is a label, else `h:<hash>`, else `''`: a version that cannot be told apart. */
function versionKeyOf(
  r: Pick<ArtifactRefDraft, "versionLabel" | "hash">,
): string {
  if (r.versionLabel !== undefined) return `v:${r.versionLabel}`;
  return r.hash === undefined ? "" : `h:${r.hash}`;
}

const utf8 = new TextEncoder();

/** Compares two strings by their UTF-8 bytes, the order of Postgres `collate "C"` (not the UTF-16 order of `<`). */
function compareBytes(a: string, b: string): number {
  const x = utf8.encode(a);
  const y = utf8.encode(b);
  const n = Math.min(x.length, y.length);
  for (let i = 0; i < n; i++) {
    const d = (x[i] ?? 0) - (y[i] ?? 0);
    if (d !== 0) return d;
  }
  return x.length - y.length;
}

/** A version by natural key. */
export interface VersionRef {
  kind: ArtifactRefDraft["kind"];
  ref: string;
  versionKey: string;
}

/** A pipeline run (`pipeline` row): the smallest name and the smallest other id any of its steps declared. */
export interface PipelineRowDraft {
  ref: string;
  name?: string;
  parentRef?: string;
  prov: Provenance;
}

export interface ArtifactRowDraft {
  kind: ArtifactRefDraft["kind"];
  ref: string;
  /** Sorted writer names, without repeats. */
  namespaces: string[];
  prov: Provenance;
}
export interface VersionRowDraft extends VersionRef {
  /** The smallest hash any span declared for the version. */
  hash?: string;
  versionLabel?: string;
  prov: Provenance;
}
/**
 * An edge between versions, declared by a span. With `stepSpanId` it goes through the step of that
 * span: `input -> step` (no output), `step -> output` (no input) or a pair. Without it, it is the
 * link no step observed (the C1 keys of a write span).
 */
export interface EdgeDraft {
  traceId: string;
  /** Span that declares the edge. */
  spanId: string;
  stepSpanId?: string;
  input?: VersionRef;
  output?: VersionRef;
  /** `matched`: a side is a plain value, which `artifact_plain_match` matches at read time. */
  link: "declared" | "matched" | "unobserved";
  prov: Provenance;
}
export interface ArtifactGraph {
  pipelines: PipelineRowDraft[];
  artifacts: ArtifactRowDraft[];
  versions: VersionRowDraft[];
  steps: StepDraft[];
  edges: EdgeDraft[];
}

function versionOf(r: ArtifactRefDraft): VersionRef {
  return { kind: r.kind, ref: r.ref, versionKey: versionKeyOf(r) };
}

/** `ingest.*` and `data.write` steps: they declare what they wrote, so a failed one gives no outputs (7-1). */
const WRITER_STEP_KINDS: ReadonlySet<StepDraft["kind"]> = new Set([
  "parse",
  "chunk",
  "embed",
  "upsert",
  "delete",
  "data-write",
]);

/**
 * The edges of one step as `[input, output]` pairs, either side absent (see `EdgeDraft`): always
 * `input -> step` and `step -> output`, plus a pair when the step derives by pairs (positional for
 * an upsert or an embedding, as declared for a generic step; `all` gives none). A failed `ingest.*`
 * keeps its inputs and drops its outputs and pairs; a failed generic step keeps what it declared
 * (7-2a writes only the outputs produced before the failure).
 */
function stepLinks(
  s: StepDraft,
): { input?: ArtifactRefDraft; output?: ArtifactRefDraft }[] {
  const dropOutputs = s.status === "failed" && WRITER_STEP_KINDS.has(s.kind);
  const outputs = dropOutputs ? [] : s.outputs;
  let pairs: { input: ArtifactRefDraft; output: ArtifactRefDraft }[] = [];
  if (!dropOutputs && s.derivation === "pairs") {
    pairs = outputs.flatMap((output, i) => {
      const input = s.inputs[i];
      return input === undefined ? [] : [{ input, output }];
    });
  } else if (!dropOutputs && s.derivation === "explicit") {
    pairs = s.pairs ?? [];
  }
  return [
    ...s.inputs.map((input) => ({ input })),
    ...outputs.map((output) => ({ output })),
    ...pairs,
  ];
}

/**
 * The writer name of the namespace of an artifact a step touches: only the step that writes it, and
 * only when it worked (`upsert` or `delete` for a chunk, `parse` for a document, `data-write` for a
 * record). None for an artifact the step only reads, derives or did not write, for a generic step
 * and for a kind a client declared.
 */
function namespaceOf(s: StepDraft, r: ArtifactRefDraft): string | undefined {
  if (s.status === "failed") return undefined;
  const writers: Readonly<Record<string, readonly StepDraft["kind"][]>> = {
    chunk: ["upsert", "delete"],
    document: ["parse"],
    record: ["data-write"],
  };
  return writers[r.kind]?.includes(s.kind) === true ? s.serviceName : undefined;
}

/** Artifacts and versions named by the edges of a graph, folded by rules that do not depend on the order. */
class Registry {
  readonly artifacts = new Map<string, ArtifactRowDraft>();
  readonly versions = new Map<string, VersionRowDraft>();

  /** Registers the artifact and version `ref` names, as seen by step `s`, and returns the version. */
  touch(s: StepDraft, ref: ArtifactRefDraft): VersionRef {
    const version = versionOf(ref);
    const artifactKey = `${ref.kind}\0${ref.ref}`;
    this.addNamespace(artifactKey, s, ref);
    const key = `${artifactKey}\0${version.versionKey}`;
    const known = this.versions.get(key);
    if (known === undefined) {
      this.versions.set(key, {
        ...version,
        ...(ref.hash === undefined ? {} : { hash: ref.hash }),
        ...(ref.versionLabel === undefined
          ? {}
          : { versionLabel: ref.versionLabel }),
        prov: s.prov,
      });
    } else if (ref.hash !== undefined) {
      known.hash =
        known.hash === undefined || compareBytes(ref.hash, known.hash) < 0
          ? ref.hash
          : known.hash;
    }
    return version;
  }

  private addNamespace(key: string, s: StepDraft, ref: ArtifactRefDraft): void {
    const namespace = namespaceOf(s, ref);
    const known = this.artifacts.get(key);
    if (known === undefined) {
      this.artifacts.set(key, {
        kind: ref.kind,
        ref: ref.ref,
        namespaces: namespace === undefined ? [] : [namespace],
        prov: s.prov,
      });
    } else if (
      namespace !== undefined &&
      !known.namespaces.includes(namespace)
    ) {
      known.namespaces = [...known.namespaces, namespace].sort(compareBytes);
    }
  }
}

/** Ids of the chunks the `ingest.chunk` steps of each trace name; a failed one declared none (7-1 review). */
function chunksNamedByTrace(
  steps: readonly StepDraft[],
): Map<string, Set<string>> {
  const named = new Map<string, Set<string>>();
  for (const s of steps.filter(
    (x) => x.kind === "chunk" && x.status !== "failed",
  )) {
    const ids = named.get(s.traceId) ?? new Set<string>();
    for (const o of s.outputs) ids.add(o.ref);
    named.set(s.traceId, ids);
  }
  return named;
}

/** The links from the document a write step names by its C1 keys to the chunks it wrote that no chunk step of its trace names. */
function unobservedEdges(
  s: StepDraft,
  document: VersionRef,
  named: ReadonlySet<string> | undefined,
  registry: Registry,
): EdgeDraft[] {
  return s.outputs
    .filter((output) => named?.has(output.ref) !== true)
    .map((output) => ({
      traceId: s.traceId,
      spanId: s.spanId,
      input: document,
      output: registry.touch(s, output),
      link: "unobserved",
      prov: s.prov,
    }));
}

/** The smaller of two texts by UTF-8 bytes; the one that exists when the other does not. */
function smallest(
  a: string | undefined,
  b: string | undefined,
): string | undefined {
  if (a === undefined || b === undefined) return a ?? b;
  return compareBytes(a, b) <= 0 ? a : b;
}

/** The pipeline run a step names, as a row; a parent that is the pipeline itself is no parent. */
function pipelineRowOf(s: StepDraft, p: NonNullable<StepDraft["pipeline"]>) {
  const row: PipelineRowDraft = { ref: p.ref, prov: s.prov };
  if (p.name !== undefined) row.name = p.name;
  if (p.parentRef !== undefined && p.parentRef !== p.ref) {
    row.parentRef = p.parentRef;
  }
  return row;
}

/** Two sightings of one run: the smallest name and the smallest parent, whatever the order. */
function foldPipeline(a: PipelineRowDraft, b: PipelineRowDraft) {
  const row: PipelineRowDraft = { ref: a.ref, prov: a.prov };
  const name = smallest(a.name, b.name);
  const parentRef = smallest(a.parentRef, b.parentRef);
  if (name !== undefined) row.name = name;
  if (parentRef !== undefined) row.parentRef = parentRef;
  return row;
}

/** Pipeline runs named by the steps, folded by rules that do not depend on the order. */
function pipelinesOf(steps: readonly StepDraft[]): PipelineRowDraft[] {
  const rows = new Map<string, PipelineRowDraft>();
  for (const s of steps) {
    if (s.pipeline === undefined) continue;
    const row = pipelineRowOf(s, s.pipeline);
    const known = rows.get(row.ref);
    rows.set(row.ref, known === undefined ? row : foldPipeline(known, row));
  }
  return [...rows.values()];
}

/** Matched when a side of the row is a plain value (`kind ''`), else declared. */
const linkOf = (input?: ArtifactRefDraft, output?: ArtifactRefDraft) =>
  input?.kind === "" || output?.kind === "" ? "matched" : "declared";

/**
 * Graph of the steps of any number of traces. A step with an unnamed input or output has no edge
 * for it. The unobserved link of an `ingest.upsert` that declares its document is dropped for the
 * chunks an `ingest.chunk` of the same trace names (that step gives the declared one).
 */
export function buildArtifactGraph(
  allSteps: readonly StepDraft[],
): ArtifactGraph {
  // The ledger has no uniqueness by span: a resent span gives the same step twice. The first wins.
  const seen = new Set<string>();
  const steps = allSteps.filter((s) => {
    const key = `${s.traceId}\0${s.spanId}`;
    if (seen.has(key)) return false;
    seen.add(key);
    return true;
  });
  const registry = new Registry();
  const edges: EdgeDraft[] = [];
  const named = chunksNamedByTrace(steps);
  for (const s of steps) {
    for (const { input, output } of stepLinks(s)) {
      edges.push({
        traceId: s.traceId,
        spanId: s.spanId,
        stepSpanId: s.spanId,
        ...(input === undefined ? {} : { input: registry.touch(s, input) }),
        ...(output === undefined ? {} : { output: registry.touch(s, output) }),
        link: linkOf(input, output),
        prov: s.prov,
      });
    }
    // The declared document is registered whether or not an unobserved edge comes out of it, so the
    // aggregates only depend on the set of spans (P6), not on which span arrives first.
    if (s.document !== undefined && s.status !== "failed") {
      edges.push(
        ...unobservedEdges(
          s,
          registry.touch(s, s.document),
          named.get(s.traceId),
          registry,
        ),
      );
    }
  }
  return {
    pipelines: pipelinesOf(steps),
    artifacts: [...registry.artifacts.values()],
    versions: [...registry.versions.values()],
    steps,
    edges,
  };
}
