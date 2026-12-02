import { sql } from "drizzle-orm";
import {
  bigint,
  boolean,
  check,
  doublePrecision,
  index,
  pgTable,
  text,
  timestamp,
  uniqueIndex,
} from "drizzle-orm/pg-core";
import { chainKey, derived, environmentFk, perTraceEvidence } from "./agent";

/**
 * Observer events (M11 T4): one row per `index.change` (C4) or `source.version` (C6) span the
 * edge worker emitted. Derived from the evidence ledger like the canonical agent tables
 * (provenance columns, `evidence_ids` = the `evidence_event.seq` of the span), RLS in migration
 * 0028. `event_id` is the observer's idempotency key (`ctxflow.observe.event_id`): the edge
 * re-sends a poll after a crash by design, and `(tenant, project, environment, event_id)` makes
 * the second write a no-op. `chunk_id`, `source_id` and the names are bounded keys (see
 * `server/normalize/keys.ts`), so they join with `context_item.item_ref`. Times are event time, kept as the text the edge sent (`mode: "string"`: microseconds survive):
 * `observed_at` is the poll that saw the change; the change happened between `since` and it.
 */
const observed = {
  /** `insert`, `update` or `delete` (C4). */
  op: text("op", { enum: ["insert", "update", "delete"] }).notNull(),
  /** Version of the chunk or original as the observed system reports it. */
  version: text("version"),
  level: text("level", { enum: ["N1", "N2"] }).notNull(),
  observedAt: timestamp("observed_at", {
    withTimezone: true,
    mode: "string",
  }).notNull(),
  since: timestamp("since", {
    withTimezone: true,
    mode: "string",
  }),
  pollIntervalS: doublePrecision("poll_interval_s"),
  configVersion: text("config_version"),
  /** The event belongs to a baseline: `observed_at` is only an upper bound of the change. */
  resync: boolean("resync").notNull().default(false),
  eventId: text("event_id").notNull(),
  /**
   * Who saw the change (ADR-013): the `observer` (edge worker polling the customer's system) or
   * the `pipeline` (the ingestion that writes the chunks and reads the sources, spans `ingest.*`).
   * A pipeline event is exact: no `since`, no poll interval, never a `resync` baseline.
   */
  origin: text("origin", { enum: ["observer", "pipeline"] })
    .notNull()
    .default("observer"),
};

const id = () =>
  bigint("id", { mode: "number" }).primaryKey().generatedAlwaysAsIdentity();

/** A change of one chunk seen by the index observer. */
export const indexEvent = pgTable(
  "index_event",
  {
    id: id(),
    ...chainKey,
    indexName: text("index_name").notNull(),
    chunkId: text("chunk_id").notNull(),
    ...observed,
    /** sha256 of the chunk text computed in the customer's database (level N2). */
    textHash: text("text_hash"),
    /** C1 keys the span declared about the chunk. */
    sourceId: text("source_id"),
    sourceVersion: text("source_version"),
    sourceHash: text("source_hash"),
    idMode: text("id_mode"),
    chunkerVersion: text("chunker_version"),
    embedModel: text("embed_model"),
    ...derived,
    ...perTraceEvidence,
  },
  (t) => [
    environmentFk("index_event_environment_fk", t),
    check("index_event_op_ck", sql`${t.op} in ('insert', 'update', 'delete')`),
    check("index_event_level_ck", sql`${t.level} in ('N1', 'N2')`),
    check(
      "index_event_origin_ck",
      sql`${t.origin} in ('observer', 'pipeline')`,
    ),
    uniqueIndex("index_event_event_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.eventId,
    ),
    index("index_event_chunk_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.indexName,
      t.chunkId,
      t.observedAt,
    ),
    /** First event of an index (is the observer already watching it at t). */
    index("index_event_index_time_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.indexName,
      t.observedAt,
    ),
    /** By chunk in every index (the C4 lookup of a context item has no index name). */
    index("index_event_chunk_only_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.chunkId,
      t.observedAt,
      t.id,
    ),
    /** Does the environment have pipeline events (they win over the observer's, ADR-013). */
    index("index_event_pipeline_idx")
      .on(t.tenantId, t.projectId, t.environmentId)
      .where(sql`${t.origin} = 'pipeline'`),
    /** By the text hash (join of a read item that carries no id, ADR-013). */
    index("index_event_text_hash_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.textHash, t.observedAt)
      .where(sql`${t.textHash} is not null`),
    /**
     * By chunk id first, for the lookups of a retrieved item (`context_item_resolved`, C4): the
     * chunk id is what the planner can tell apart; led by the tenant, project and environment it
     * looks as selective as the by-index indexes and the planner walks the wrong one.
     */
    index("index_event_chunk_first_idx").on(
      t.chunkId,
      t.environmentId,
      t.observedAt,
      t.id,
    ),
    /** By C1 source id in every index (freshness and lag of a source: the chunks it feeds). */
    index("index_event_source_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.sourceId,
      t.observedAt,
      t.id,
    ),
  ],
);

/** A publication of one original seen by the source observer. */
export const sourceEvent = pgTable(
  "source_event",
  {
    id: id(),
    ...chainKey,
    sourceName: text("source_name").notNull(),
    /** `ctxflow.source_id` (C1): the document id. */
    sourceId: text("source_id").notNull(),
    /**
     * What the source id names: a `document` (an original the observers and `ingest.*` report) or a
     * `record` (a row a `data.write` reports). The same id can be both: every join with items
     * matches the kind (D21).
     */
    kind: text("kind", { enum: ["document", "record"] })
      .notNull()
      .default("document"),
    /**
     * Trace and span of the `data.write` that reported the event (6-2). Null for observer events and
     * always null in the chain key: the key does not carry the trace.
     */
    traceRef: text("trace_ref"),
    spanRef: text("span_ref"),
    /** Span of the tool call the `data.write` ran in (the `tool_call.span_ref` of the trace's turn); null outside a tool. */
    toolSpanRef: text("tool_span_ref"),
    /**
     * A `record` event: the declared `ctxflow.data.source` and the record id it wrote, stored apart
     * because `source_id` is `<source>/<id>` and either part may hold a `/`, so it cannot be split.
     * Null for a `document`.
     */
    dataSource: text("data_source"),
    recordId: text("record_id"),
    ...observed,
    /** Hash of the original computed in the customer's network (level N2). */
    sourceHash: text("source_hash"),
    etag: text("etag"),
    lastModified: timestamp("last_modified", {
      withTimezone: true,
      mode: "string",
    }),
    size: bigint("size", { mode: "number" }),
    ...derived,
    ...perTraceEvidence,
  },
  (t) => [
    environmentFk("source_event_environment_fk", t),
    check("source_event_op_ck", sql`${t.op} in ('insert', 'update', 'delete')`),
    check("source_event_level_ck", sql`${t.level} in ('N1', 'N2')`),
    check(
      "source_event_origin_ck",
      sql`${t.origin} in ('observer', 'pipeline')`,
    ),
    check("source_event_kind_ck", sql`${t.kind} in ('document', 'record')`),
    uniqueIndex("source_event_event_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.eventId,
    ),
    index("source_event_source_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.sourceName,
      t.sourceId,
      t.observedAt,
    ),
    /** Latest record write of the environment (Data received): only the record events are in it. */
    index("source_event_record_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.observedAt)
      .where(sql`${t.kind} = 'record'`),
    index("source_event_pipeline_idx")
      .on(t.tenantId, t.projectId, t.environmentId)
      .where(sql`${t.origin} = 'pipeline'`),
    /** Writes of one trace: a rebuild by `trace_ref` and the join to the turn. */
    index("source_event_trace_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.traceRef)
      .where(sql`${t.traceRef} is not null`),
    /** By source id in every source (the C6 lookup of a context item has no source name). */
    index("source_event_source_only_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.sourceId,
      t.observedAt,
      t.id,
    ),
  ],
);
