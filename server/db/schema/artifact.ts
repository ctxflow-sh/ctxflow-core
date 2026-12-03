import { sql } from "drizzle-orm";
import {
  bigint,
  check,
  index,
  integer,
  jsonb,
  pgTable,
  text,
  timestamp,
  unique,
  uniqueIndex,
} from "drizzle-orm/pg-core";
import {
  chainIdUnique,
  chainKey,
  derived,
  environmentFk,
  parentFk,
  perTraceEvidence,
} from "./agent";

const id = () =>
  bigint("id", { mode: "number" }).primaryKey().generatedAlwaysAsIdentity();

/**
 * Provenance graph of the data side (ADR-019, phase 7): `artifact` (a document, chunk or record by
 * identity), `artifact_version` (its versions), `step` (one ingestion span) and `artifact_edge`
 * (input version -> step -> output version). Derived like the rest of `agent.ts` (P6): the
 * normalizer fills it from the `ingest.*` and `data.write` spans, a re-normalization rebuilds it.
 * `artifact` and `artifact_version` are aggregates merged by commutative rules (never deleted but
 * by a reset); `step` and `artifact_edge` are per-trace rows rebuilt with their trace. RLS (tenant
 * AND project, FORCE) lives in migration 0062_artifact_graph.sql, NOT here.
 */

/** An artifact by identity `(environment, kind, artifact_ref)`; the namespace is an attribute, not part of the key. */
export const artifact = pgTable(
  "artifact",
  {
    id: id(),
    ...chainKey,
    /** `document`, `chunk` or `record` in 7-1; no CHECK so later specs add kinds without a migration. */
    kind: text("kind").notNull(),
    /** Bounded id (`boundKey`): `chunk_id`, `source_id` or `<data_source>/<record_id>`. */
    artifactRef: text("artifact_ref").notNull(),
    /** Sorted union of the writer names (`service.name`) that wrote it. */
    namespaces: text("namespaces")
      .array()
      .notNull()
      .default(sql`'{}'::text[]`),
    ...derived,
  },
  (t) => [
    environmentFk("artifact_environment_fk", t),
    chainIdUnique("artifact_chain_id_uq", t),
    uniqueIndex("artifact_key_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.kind,
      t.artifactRef,
    ),
  ],
);

/** One version of an artifact. `version_key`: `v:<label>`, else `h:<hash>`, else `''` (unknown). */
export const artifactVersion = pgTable(
  "artifact_version",
  {
    id: id(),
    ...chainKey,
    artifactId: bigint("artifact_id", { mode: "number" }).notNull(),
    versionKey: text("version_key").notNull(),
    /** The smallest hash seen for the version (`least` ignores nulls, so arrival order does not matter). */
    hash: text("hash"),
    versionLabel: text("version_label"),
    ...derived,
  },
  (t) => [
    environmentFk("artifact_version_environment_fk", t),
    parentFk("artifact_version_artifact_fk", t, t.artifactId, artifact),
    chainIdUnique("artifact_version_chain_id_uq", t),
    uniqueIndex("artifact_version_key_uq").on(t.artifactId, t.versionKey),
    index("artifact_version_hash_idx")
      .on(t.tenantId, t.projectId, t.environmentId, t.hash)
      .where(sql`${t.hash} is not null`),
  ],
);

/** One ingestion span (`ingest.*`, `data.write`), also when it failed. Per-trace row. */
export const step = pgTable(
  "step",
  {
    id: id(),
    ...chainKey,
    traceRef: text("trace_ref").notNull(),
    spanRef: text("span_ref").notNull(),
    /** the span name (`ingest.chunk`, `data.write`...); 7-2b will read `ctxflow.step.name` when a span declares it. */
    name: text("name").notNull(),
    status: text("status", { enum: ["ok", "failed"] }).notNull(),
    /** Attempt number of a retried step; no span attribute carries it yet. */
    attempt: integer("attempt"),
    startedAt: timestamp("started_at", { withTimezone: true }).notNull(),
    /** Null when the span has no end time. */
    endedAt: timestamp("ended_at", { withTimezone: true }),
    serviceName: text("service_name"),
    /** C1 and C2 keys of the span as they arrived (`chunker_version`, `embed_model`, `id_mode`...). */
    declared: jsonb("declared").$type<Record<string, string>>(),
    ...derived,
    ...perTraceEvidence,
  },
  (t) => [
    environmentFk("step_environment_fk", t),
    chainIdUnique("step_chain_id_uq", t),
    check("step_status_ck", sql`${t.status} in ('ok', 'failed')`),
    uniqueIndex("step_key_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceRef,
      t.spanRef,
    ),
  ],
);

/**
 * An edge between versions. With a step: `input -> step` (output null), `step -> output` (input
 * null) or an explicit pair `input -> output` through the step. Without a step: the `unobserved`
 * link of the C1 keys of a write span (ADR-019 rule 5). Per-trace row.
 */
export const artifactEdge = pgTable(
  "artifact_edge",
  {
    id: id(),
    ...chainKey,
    traceRef: text("trace_ref").notNull(),
    /** The span that declares the edge. */
    spanRef: text("span_ref").notNull(),
    stepId: bigint("step_id", { mode: "number" }),
    inputVersionId: bigint("input_version_id", { mode: "number" }),
    outputVersionId: bigint("output_version_id", { mode: "number" }),
    /** `matched` is reserved for 7-2b; `confidence` of `derived` is the provenance of the row. */
    linkConfidence: text("link_confidence", {
      enum: ["declared", "matched", "unobserved"],
    }).notNull(),
    ...derived,
    ...perTraceEvidence,
  },
  (t) => [
    environmentFk("artifact_edge_environment_fk", t),
    parentFk("artifact_edge_step_fk", t, t.stepId, step).onDelete("cascade"),
    parentFk(
      "artifact_edge_input_version_fk",
      t,
      t.inputVersionId,
      artifactVersion,
    ),
    parentFk(
      "artifact_edge_output_version_fk",
      t,
      t.outputVersionId,
      artifactVersion,
    ),
    check(
      "artifact_edge_link_confidence_ck",
      sql`${t.linkConfidence} in ('declared', 'matched', 'unobserved')`,
    ),
    check(
      "artifact_edge_version_ck",
      sql`${t.inputVersionId} is not null or ${t.outputVersionId} is not null`,
    ),
    check(
      "artifact_edge_unobserved_ck",
      sql`${t.stepId} is not null or (${t.inputVersionId} is not null and ${t.outputVersionId} is not null and ${t.linkConfidence} = 'unobserved')`,
    ),
    unique("artifact_edge_key_uq")
      .on(
        t.tenantId,
        t.projectId,
        t.environmentId,
        t.traceRef,
        t.spanRef,
        t.inputVersionId,
        t.outputVersionId,
      )
      .nullsNotDistinct(),
    index("artifact_edge_input_idx").on(t.inputVersionId),
    index("artifact_edge_output_idx").on(t.outputVersionId),
    index("artifact_edge_step_idx").on(t.stepId),
    index("artifact_edge_trace_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceRef,
    ),
  ],
);
