/**
 * Provenance graph of the data side (ADR-019, 7-1): from the steps of the touched traces, the
 * artifacts, their versions and the edges between versions. Pure, one place for the identity of
 * a version (`versionKeyOf`) and for the edges of a step, so the store and later specs share them.
 *
 * Identity is `(kind, ref)`, a version is its label, else its hash, else unknown (`''`): two spans
 * that name the same `(kind, ref, version)` point at the same version row, in whatever trace they
 * are, which is the join between traces. Steps and edges depend only on their own trace; artifacts
 * and versions are folded by rules that do not depend on the order (union, smallest hash), so an
 * incremental run and a rebuild give the same rows (P6).
 */
import type { ArtifactRefDraft, Provenance, StepDraft } from "./types";

/** `v:<label>` if there is a label, else `h:<hash>`, else `''`: a version that cannot be told apart. */
function versionKeyOf(
  r: Pick<ArtifactRefDraft, "versionLabel" | "hash">,
): string {
  if (r.versionLabel !== undefined) return `v:${r.versionLabel}`;
  return r.hash === undefined ? "" : `h:${r.hash}`;
}

/** A version by natural key. */
export interface VersionRef {
  kind: ArtifactRefDraft["kind"];
  ref: string;
  versionKey: string;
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
  link: "declared" | "unobserved";
  prov: Provenance;
}
export interface ArtifactGraph {
  artifacts: ArtifactRowDraft[];
  versions: VersionRowDraft[];
  steps: StepDraft[];
  edges: EdgeDraft[];
}

function versionOf(r: ArtifactRefDraft): VersionRef {
  return { kind: r.kind, ref: r.ref, versionKey: versionKeyOf(r) };
}

/** The edges of one step as `[input, output]` pairs, either side absent (see `EdgeDraft`). A failed step keeps its inputs and drops its outputs. */
function stepLinks(
  s: StepDraft,
): { input?: ArtifactRefDraft; output?: ArtifactRefDraft }[] {
  const outputs = s.status === "failed" ? [] : s.outputs;
  if (s.derivation === "pairs") {
    if (outputs.length === 0) return s.inputs.map((input) => ({ input }));
    return outputs.flatMap((output, i) => {
      const input = s.inputs[i];
      return input === undefined ? [] : [{ input, output }];
    });
  }
  return [
    ...s.inputs.map((input) => ({ input })),
    ...outputs.map((output) => ({ output })),
  ];
}

/** The writer name of the namespace of an artifact a step touches; none for an artifact the step only reads or does not own. */
function namespaceOf(s: StepDraft, r: ArtifactRefDraft): string | undefined {
  if (r.kind === "document")
    return s.kind === "parse" ? s.serviceName : undefined;
  return s.serviceName;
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
        known.hash === undefined || ref.hash < known.hash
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
      known.namespaces = [...known.namespaces, namespace].sort();
    }
  }
}

/** Ids of the chunks the `ingest.chunk` steps of each trace name, also when the step failed. */
function chunksNamedByTrace(
  steps: readonly StepDraft[],
): Map<string, Set<string>> {
  const named = new Map<string, Set<string>>();
  for (const s of steps.filter((x) => x.kind === "chunk")) {
    const ids = named.get(s.traceId) ?? new Set<string>();
    for (const o of s.outputs) ids.add(o.ref);
    named.set(s.traceId, ids);
  }
  return named;
}

/** The links from the document a write step names by its C1 keys to the chunks it wrote that no chunk step of its trace names. */
function unobservedEdges(
  s: StepDraft,
  named: ReadonlySet<string> | undefined,
  registry: Registry,
): EdgeDraft[] {
  const { document } = s;
  if (document === undefined || s.status === "failed") return [];
  return s.outputs
    .filter((output) => named?.has(output.ref) !== true)
    .map((output) => ({
      traceId: s.traceId,
      spanId: s.spanId,
      input: registry.touch(s, document),
      output: registry.touch(s, output),
      link: "unobserved",
      prov: s.prov,
    }));
}

/**
 * Graph of the steps of any number of traces. A step with an unnamed input or output has no edge
 * for it. The unobserved link of an `ingest.upsert` that declares its document is dropped for the
 * chunks an `ingest.chunk` of the same trace names (that step gives the declared one).
 */
export function buildArtifactGraph(steps: readonly StepDraft[]): ArtifactGraph {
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
        link: "declared",
        prov: s.prov,
      });
    }
    edges.push(...unobservedEdges(s, named.get(s.traceId), registry));
  }
  return {
    artifacts: [...registry.artifacts.values()],
    versions: [...registry.versions.values()],
    steps: [...steps],
    edges,
  };
}
