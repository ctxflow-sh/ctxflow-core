/**
 * Contract of the provenance graph (7-3, ADR-019): the chain of an item, an artifact or a pipeline run,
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
export type VersionState = "current" | "replaced" | "deleted" | "unknown";

/** Freshness of a link or of a whole chain at the time the item was read (7-4); never `current` from `unknown`. */
export const CHAIN_STATES = ["current", "stale", "unknown"] as const;
type ChainState = (typeof CHAIN_STATES)[number];

/** Why one version was judged as it was at the read (`artifact_state_at`). */
export const LINK_REASONS = [
  "latest_at_read",
  "newer_version",
  "deleted",
  "no_version",
  "not_written_before_read",
  "unclear_later_write",
  "no_retrieval_time",
] as const;
export type LinkReason = (typeof LINK_REASONS)[number];

/** Why the whole chain of an item was judged as it was. */
export type ChainReason =
  | "judged_current"
  | "newer_version"
  | "deleted"
  | "chain_cut"
  | "unclear"
  | "no_versions"
  | "ambiguous_item"
  | "no_retrieval_time";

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

/** How a context item was resolved to an artifact (contract C-1 of 7-1). */
export type ConsumptionMatch = "version" | "live" | "ambiguous" | "artifact";

/** Facts a visible name is made of (`displayName`); null when unknown. */
export interface ArtifactFacts {
  sourceTitle: string | null;
  sourceId: string | null;
  chunkOrdinal: number | null;
  dataSource: string | null;
}

export interface ArtifactNode {
  /** Stable in the response and across requests: `artifact:<id>:<version id or 0>`. */
  id: string;
  type: "artifact";
  /** `document`, `chunk`, `record`, a kind a client declared, or `""` for a plain value. */
  kind: string;
  ref: string;
  /** Steps from the start: 0 is the start. */
  depth: number;
  start: boolean;
  /**
   * `v:<label>`, `h:<hash>`; null for a node of unknown version, which stands for every version of the
   * artifact the walk met with it (the versions seen with it are folded into this one node).
   */
  versionKey: string | null;
  versionLabel: string | null;
  /** 1-based, by first time the artifact was seen with it; null when never seen in a write. */
  versionOrdinal: number | null;
  firstSeenAt: string | null;
  versionState: VersionState;
  nowVersionLabel: string | null;
  /** Names of the writers (`service.name`) that wrote it. */
  namespaces: string[];
  /** A plain value: `value` (the id is the value) or `value_hash` (the id is its sha256). Null for a declared artifact. */
  plain: "value" | "value_hash" | null;
  /**
   * `candidates`: how many declared artifacts a plain value matches (it stays a plain node), or how many
   * artifact versions an item resolved to (each is a start node, `start.match = "ambiguous"`).
   */
  ambiguous: { candidates: number } | null;
  facts: ArtifactFacts;
  /**
   * The state of this version when the item was read (7-4); null for any start but an item, and for a
   * node the verdict left out (it judges 200 nodes at most). The box shows the state NOW (`versionState`).
   */
  atRead: AtRead | null;
}

/** The verdict of one version at the read of an item. */
export interface AtRead {
  state: ChainState;
  reason: LinkReason;
  /** Label of the version that made it `stale`; null when it has none or the cause is a delete. */
  newerVersionLabel: string | null;
  /** ISO 8601: when the write that made it `stale` happened. */
  newerAt: string | null;
  /** `step:<id>` of the step that wrote it, when an edge says so. */
  newerStepId: string | null;
}

/** The inputs of a failed step of the runs of the chain that did not get through (`step_omission`). */
export interface ChainGap {
  /** `step:<id>`: the id of a step node. */
  stepId: string;
  name: string;
  notThrough: number;
}

/** Freshness of the chain of an item at the time it was read; only with `start=item` (7-4). */
export interface ChainFreshness {
  state: ChainState;
  reason: ChainReason;
  /** ISO 8601: the time of the read the verdict is about. */
  at: string | null;
  /** Nodes that are `stale`, closest to the item first, at most `MAX_CHAIN_LISTED`. */
  staleNodeIds: string[];
  /** Nodes with no version: they do not block `current`, they cannot be judged. */
  unjudged: number;
  /** Failed steps of the runs of the chain with inputs that did not get through, at most `MAX_CHAIN_LISTED`. */
  gaps: ChainGap[];
}

export interface StepNode {
  /** `step:<id>`. */
  id: string;
  type: "step";
  /** Declared name, else the span name (`ingest.chunk`...). */
  name: string;
  status: "ok" | "failed";
  /** A failed attempt a later one took over. */
  superseded: boolean;
  attempt: number | null;
  startedAt: string;
  endedAt: string | null;
  serviceName: string | null;
  /** Ref of the run page this step belongs to; null when it has none (a step with no pipeline in a trace that has some). */
  runRef: string | null;
  traceId: string;
  spanId: string;
  /** The C1 and C2 keys the span declared, as received (text only). */
  declared: Record<string, string>;
  depth: number;
}

export interface TurnNode {
  /** `turn:<ref>`. */
  id: string;
  type: "turn";
  turnRef: string;
  seq: number | null;
  conversationRef: string | null;
  conversationTitle: string | null;
  /** ISO 8601 first time the conversation was seen; null with no conversation. It names an untitled conversation (`displayName`). */
  conversationStartedAt: string | null;
  startedAt: string | null;
  depth: number;
}

export interface GroupNode {
  /** `group:<groupKey>`. */
  id: string;
  type: "group";
  /** What `expand` takes: `<step node id>|in|<kind>` or `<step node id>|out|<kind>` for artifacts, `turns|<artifact node id>` for turns. */
  groupKey: string;
  of: "artifact" | "turn";
  /** Artifact kind of the members; null for turns. */
  kind: string | null;
  count: number;
  /** Members by version state; empty for turns. */
  states: Partial<Record<VersionState, number>>;
  depth: number;
}

export type ProvenanceNode = ArtifactNode | StepNode | TurnNode | GroupNode;

/**
 * An edge of the graph. The graph is not always acyclic: a step that reads and writes the same artifact
 * version (`ingest.upsert`: `chunk@h -> upsert -> chunk@h`) gives a 2-cycle, so an edge may go back to a
 * node of lower or equal `depth`. A client that lays the graph out must tolerate it.
 */
export interface ProvenanceEdge {
  id: string;
  from: string;
  to: string;
  /** `derivation`: input -> step, step -> output, or the unobserved link between versions. `consumption`: artifact -> turn. */
  kind: "derivation" | "consumption";
  /** Derivation only. `matched`: a side is a plain value joined by id or hash; `unobserved`: no step observed (ADR rule 5). */
  confidence: "declared" | "matched" | "unobserved" | null;
  /** Input -> step only, on a forward walk: why nothing came out of it. */
  ended: "failed" | "discarded" | "no_output" | null;
  /** Consumption only. */
  match: ConsumptionMatch | null;
}

export interface ProvenanceGraph {
  /** The direction applied. */
  direction: "backward" | "forward";
  nodes: ProvenanceNode[];
  edges: ProvenanceEdge[];
  start: {
    /** How the start item resolved (`none`: it is not in the graph); null for a start that is no item. */
    match: ConsumptionMatch | "none" | null;
  };
  bounds: {
    /** Depth the walk was allowed. */
    depth: number;
    /** The walk stopped at the depth with more to see. */
    depthReached: boolean;
    /** The walk stopped at its row limit. */
    hopsCut: boolean;
    /** Nodes left out of the response (40 at most are sent), and run start artifacts beyond the 100 a run gives. */
    nodesCut: number;
  };
  /** The environment has at least one step: false says the pipelines are not instrumented (P8). */
  instrumented: boolean;
  /** Freshness of the chain at the read; null for any start but an item, and for an item in no graph (7-4). */
  chain: ChainFreshness | null;
}
