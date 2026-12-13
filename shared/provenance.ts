/**
 * Contract of the provenance graph: the chain of an item, an artifact or a pipeline run,
 * walked backward (where it came from) or forward (what came of it). One definition for the server and
 * the web: the response is a `ProvenanceGraph` and the query is `provenanceQuerySchema`. Nothing here
 * carries content: only ids, versions, declared names, counts and states.
 */
import { z } from "zod";

/** Steps the walk goes back or forward by default, and at most. */
const DEFAULT_PROVENANCE_DEPTH = 6;
const MAX_PROVENANCE_DEPTH = 12;
/** Hard cap of nodes of one response; what does not fit is counted in `bounds.nodesCut`. */
export const MAX_PROVENANCE_NODES = 40;
/** Siblings of one step and side (or turns of one artifact) above this many are one `group` node. */
export const PROVENANCE_GROUP_THRESHOLD = 6;
/** Members one expanded group shows; the rest stays in the group. */
export const MAX_EXPANDED_GROUP = 100;
/** Group keys `expand` takes at once. */
const MAX_EXPAND_KEYS = 8;

const ref = z.string().min(1).max(256);

/** `expand`: up to `MAX_EXPAND_KEYS` group keys, comma separated. */
const expandField = z
  .string()
  .max(4000)
  .transform((value) => value.split(",").filter((key) => key !== ""))
  .pipe(z.array(z.string().min(1).max(400)).max(MAX_EXPAND_KEYS))
  .optional();

const walkFields = {
  /** Default: `backward` from an item or an artifact, `forward` from a run. */
  direction: z.enum(["backward", "forward"]).optional(),
  depth: z.coerce
    .number()
    .int()
    .min(1)
    .max(MAX_PROVENANCE_DEPTH)
    .default(DEFAULT_PROVENANCE_DEPTH),
  expand: expandField,
};

/**
 * Query of `GET /api/environments/:environmentId/provenance`. `start=item`: a context item of a turn
 * by `(turn, call, rank)`: the turn ref, the hashed `spanRef` of its tool call (`ToolCallView.spanRef`, the `span_ref` column) and
 * the rank of the item. `start=run`: a run by its ref. `start=artifact`: an artifact by kind and ref
 * (`kind` is empty for a plain value) and, optionally, a version by `versionKey`; with no version,
 * the newest version the steps name.
 */
export const provenanceQuerySchema = z.discriminatedUnion("start", [
  z.object({
    start: z.literal("item"),
    turn: ref,
    call: ref,
    rank: z.coerce.number().int().min(0).max(1_000_000),
    ...walkFields,
  }),
  z.object({ start: z.literal("run"), run: ref, ...walkFields }),
  z.object({
    start: z.literal("artifact"),
    kind: z.string().max(200),
    ref: z.string().min(1).max(4096),
    version: z.string().max(4096).optional(),
    ...walkFields,
  }),
]);
export type ProvenanceQuery = z.infer<typeof provenanceQuerySchema>;

/**
 * State of a version NOW (not when an item read it): `current` has a live row; `replaced` has none but
 * another version of the artifact does (`nowVersionLabel`); `deleted` has none and the artifact had some;
 * `unknown` has no state rows or names no version. Never `current` from `unknown`.
 */
const versionStateSchema = z.enum([
  "current",
  "replaced",
  "deleted",
  "unknown",
]);
export type VersionState = z.infer<typeof versionStateSchema>;

/** Freshness of a link or of a whole chain at the time the item was read; never `current` from `unknown`. */
const chainStateSchema = z.enum(["current", "stale", "unknown"]);

/** Why one version was judged as it was at the read (`artifactStatesAt`). */
const linkReasonSchema = z.enum([
  "latest_at_read",
  "newer_version",
  "deleted",
  "no_version",
  "not_written_before_read",
  "unclear_later_write",
  "no_retrieval_time",
]);
export type LinkReason = z.infer<typeof linkReasonSchema>;

/** Why the whole chain of an item was judged as it was. */
const chainReasonSchema = z.enum([
  "judged_current",
  "newer_version",
  "deleted",
  "chain_cut",
  "unclear",
  "no_versions",
  "ambiguous_item",
  "no_retrieval_time",
]);
export type ChainReason = z.infer<typeof chainReasonSchema>;

/** One sentence per reason, for the line the chain shows (no content, no ids). */
export const LINK_REASON_TEXT: Record<LinkReason, string> = {
  latest_at_read: "no newer version had been written when it was read",
  newer_version: "a newer version was written before it was read",
  deleted: "it was deleted before it was read",
  no_version: "its version is not known",
  not_written_before_read: "no write of this version was seen before the read",
  unclear_later_write:
    "another write came after it and the two cannot be ordered",
  no_retrieval_time: "the time of the read is not known",
};
export const CHAIN_REASON_TEXT: Record<ChainReason, string> = {
  judged_current: "no link had a newer version when the item was read",
  newer_version: "a newer version of a link was written before the read",
  deleted: "a link was deleted before the read",
  chain_cut: "the chain is longer than what was checked",
  unclear: "some links cannot be ordered against the read",
  no_versions: "no link has a known version",
  ambiguous_item: "the item matches more than one artifact",
  no_retrieval_time: "the time of the read is not known",
};

/** Most nodes of artifact one chain verdict judges; more is `chain_cut`. */
export const MAX_CHAIN_NODES = 200;
/** Most stale nodes and most gaps one chain lists. */
export const MAX_CHAIN_LISTED = 10;

/** How a context item was resolved to an artifact. */
const consumptionMatchSchema = z.enum([
  "version",
  "live",
  "ambiguous",
  "artifact",
]);
export type ConsumptionMatch = z.infer<typeof consumptionMatchSchema>;

/** Facts a visible name is made of (`displayName`); null when unknown. */
const artifactFactsSchema = z.object({
  sourceTitle: z.string().nullable(),
  sourceId: z.string().nullable(),
  chunkOrdinal: z.number().int().nullable(),
  dataSource: z.string().nullable(),
});
export type ArtifactFacts = z.infer<typeof artifactFactsSchema>;

/** The verdict of one version at the read of an item. */
const atReadSchema = z.object({
  state: chainStateSchema,
  reason: linkReasonSchema,
  /** Label of the version that made it `stale`; null when it has none or the cause is a delete. */
  newerVersionLabel: z.string().nullable(),
  /** ISO 8601: when the write that made it `stale` happened. */
  newerAt: z.string().nullable(),
  /** `step:<id>` of the step that wrote it, when an edge says so. */
  newerStepId: z.string().nullable(),
});
export type AtRead = z.infer<typeof atReadSchema>;

const artifactNodeSchema = z.object({
  /** Stable in the response and across requests: `artifact:<id>:<version id or 0>`. */
  id: z.string(),
  type: z.literal("artifact"),
  /** `document`, `chunk`, `record`, a kind a client declared, or `""` for a plain value. */
  kind: z.string(),
  ref: z.string(),
  /** Steps from the start: 0 is the start. */
  depth: z.number().int(),
  start: z.boolean(),
  /**
   * `v:<label>`, `h:<hash>`; null for a node of unknown version, which stands for every version of the
   * artifact the walk met with it (the versions seen with it are folded into this one node).
   */
  versionKey: z.string().nullable(),
  versionLabel: z.string().nullable(),
  /** 1-based, by first time the artifact was seen with it; null when never seen in a write. */
  versionOrdinal: z.number().int().nullable(),
  firstSeenAt: z.string().nullable(),
  versionState: versionStateSchema,
  nowVersionLabel: z.string().nullable(),
  /** Names of the writers (`service.name`) that wrote it. */
  namespaces: z.array(z.string()),
  /** A plain value: `value` (the id is the value) or `value_hash` (the id is its sha256). Null for a declared artifact. */
  plain: z.enum(["value", "value_hash"]).nullable(),
  /**
   * `candidates`: how many declared artifacts a plain value matches (it stays a plain node), or how many
   * artifact versions an item resolved to (each is a start node, `start.match = "ambiguous"`).
   */
  ambiguous: z.object({ candidates: z.number().int() }).nullable(),
  facts: artifactFactsSchema,
  /**
   * The state of this version when the item was read; null for any start but an item, and for a
   * node the verdict left out (it judges 200 nodes at most). The box shows the state NOW (`versionState`).
   */
  atRead: atReadSchema.nullable(),
});
export type ArtifactNode = z.infer<typeof artifactNodeSchema>;

/** The inputs of a failed step of the runs of the chain that did not get through. */
const chainGapSchema = z.object({
  /** `step:<id>`: the id of a step node. */
  stepId: z.string(),
  name: z.string(),
  notThrough: z.number().int(),
});
export type ChainGap = z.infer<typeof chainGapSchema>;

/** Freshness of the chain of an item at the time it was read; only with `start=item`. */
const chainFreshnessSchema = z.object({
  state: chainStateSchema,
  reason: chainReasonSchema,
  /** ISO 8601: the time of the read the verdict is about. */
  at: z.string().nullable(),
  /** Nodes that are `stale`, closest to the item first, at most `MAX_CHAIN_LISTED`. */
  staleNodeIds: z.array(z.string()),
  /** Nodes with no version: they do not block `current`, they cannot be judged. */
  unjudged: z.number().int(),
  /** Failed steps of the runs of the chain with inputs that did not get through, at most `MAX_CHAIN_LISTED`. */
  gaps: z.array(chainGapSchema),
});
export type ChainFreshness = z.infer<typeof chainFreshnessSchema>;

const stepNodeSchema = z.object({
  /** `step:<id>`. */
  id: z.string(),
  type: z.literal("step"),
  /** Declared name, else the span name (`ingest.chunk`...). */
  name: z.string(),
  status: z.enum(["ok", "failed"]),
  /** A failed attempt a later one took over. */
  superseded: z.boolean(),
  attempt: z.number().int().nullable(),
  startedAt: z.string(),
  endedAt: z.string().nullable(),
  serviceName: z.string().nullable(),
  /** Ref of the run page this step belongs to; null when it has none (a step with no pipeline in a trace that has some). */
  runRef: z.string().nullable(),
  traceId: z.string(),
  spanId: z.string(),
  /** The C1 and C2 keys the span declared, as received (text only). */
  declared: z.record(z.string(), z.string()),
  depth: z.number().int(),
});
export type StepNode = z.infer<typeof stepNodeSchema>;

const turnNodeSchema = z.object({
  /** `turn:<ref>`. */
  id: z.string(),
  type: z.literal("turn"),
  turnRef: z.string(),
  seq: z.number().int().nullable(),
  conversationRef: z.string().nullable(),
  conversationTitle: z.string().nullable(),
  /** ISO 8601 first time the conversation was seen; null with no conversation. It names an untitled conversation (`displayName`). */
  conversationStartedAt: z.string().nullable(),
  startedAt: z.string().nullable(),
  depth: z.number().int(),
});
export type TurnNode = z.infer<typeof turnNodeSchema>;

const groupNodeSchema = z.object({
  /** `group:<groupKey>`. */
  id: z.string(),
  type: z.literal("group"),
  /** What `expand` takes: `<step node id>|in|<kind>` or `<step node id>|out|<kind>` for artifacts, `turns|<artifact node id>` for turns. */
  groupKey: z.string(),
  of: z.enum(["artifact", "turn"]),
  /** Artifact kind of the members; null for turns. */
  kind: z.string().nullable(),
  count: z.number().int(),
  /** Members by version state; empty for turns. */
  states: z.partialRecord(versionStateSchema, z.number().int()),
  depth: z.number().int(),
});
export type GroupNode = z.infer<typeof groupNodeSchema>;

const provenanceNodeSchema = z.discriminatedUnion("type", [
  artifactNodeSchema,
  stepNodeSchema,
  turnNodeSchema,
  groupNodeSchema,
]);
export type ProvenanceNode = z.infer<typeof provenanceNodeSchema>;

/**
 * An edge of the graph. The graph is not always acyclic: a step that reads and writes the same artifact
 * version (`ingest.upsert`: `chunk@h -> upsert -> chunk@h`) gives a 2-cycle, so an edge may go back to a
 * node of lower or equal `depth`. A client that lays the graph out must tolerate it.
 */
const provenanceEdgeSchema = z.object({
  id: z.string(),
  from: z.string(),
  to: z.string(),
  /** `derivation`: input -> step, step -> output, or the unobserved link between versions. `consumption`: artifact -> turn. */
  kind: z.enum(["derivation", "consumption"]),
  /** Derivation only. `matched`: a side is a plain value joined by id or hash; `unobserved`: no step observed (ADR rule 5). */
  confidence: z.enum(["declared", "matched", "unobserved"]).nullable(),
  /** Input -> step only, on a forward walk: why nothing came out of it. */
  ended: z.enum(["failed", "discarded", "no_output"]).nullable(),
  /** Consumption only. */
  match: consumptionMatchSchema.nullable(),
});
export type ProvenanceEdge = z.infer<typeof provenanceEdgeSchema>;

export const provenanceGraphSchema = z.object({
  /** The direction applied. */
  direction: z.enum(["backward", "forward"]),
  nodes: z.array(provenanceNodeSchema),
  edges: z.array(provenanceEdgeSchema),
  start: z.object({
    /** How the start item resolved (`none`: it is not in the graph); null for a start that is no item. */
    match: z.union([consumptionMatchSchema, z.literal("none")]).nullable(),
  }),
  bounds: z.object({
    /** Depth the walk was allowed. */
    depth: z.number().int(),
    /** The walk stopped at the depth with more to see. */
    depthReached: z.boolean(),
    /** The walk stopped at its row limit. */
    hopsCut: z.boolean(),
    /** Nodes left out of the response (40 at most are sent), and run start artifacts beyond the 100 a run gives. */
    nodesCut: z.number().int(),
  }),
  /** The environment has at least one step: false says the pipelines are not instrumented. */
  instrumented: z.boolean(),
  /** Freshness of the chain at the read; null for any start but an item, and for an item in no graph. */
  chain: chainFreshnessSchema.nullable(),
});
export type ProvenanceGraph = z.infer<typeof provenanceGraphSchema>;
