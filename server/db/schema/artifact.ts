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

/** What a step keeps of the span as it came: C1 and C2 keys of an ingest span (text), `truncated` and `ignored` of a generic step. */
export type StepDeclared = Record<string, string | boolean | string[]>;

/** An artifact by identity `(environment, kind, artifact_ref)`; the namespace is an attribute, not part of the key. */
export const artifact = pgTable(
  "artifact",
  {
    id: id(),
    ...chainKey,
    /** `document`, `chunk`, `record`, a kind a client declared, or `''` for a plain value (7-2b); no CHECK so later specs add kinds without a migration. */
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
    // The match of a plain value looks an artifact up by ref alone (`artifact_plain_match`).
    index("artifact_ref_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.artifactRef,
    ),
  ],
);

/**
 * A run of a pipeline (7-2b), by the id the application gave it. Aggregate like `conversation`: the
 * name is the smallest one any step declared, the parent the smallest other id (`parent_ref` is
 * text, no FK: a child can arrive before its parent, in another process). Commutative, so an
 * incremental run and a rebuild give the same row; the run's times and status are the view
 * `pipeline_run`. RLS in migration 0064_pipelines_steps.sql.
 */
export const pipeline = pgTable(
  "pipeline",
  {
    id: id(),
    ...chainKey,
    /** Bounded `ctxflow.pipeline.id`. */
    pipelineRef: text("pipeline_ref").notNull(),
    /**
     * Opaque id for URLs, stable across a replay: `stableRef(environment_id, pipeline_ref)` (see
     * `server/utils/ref.ts`; migration 0065 fills the old rows with the same formula in SQL).
     */
    ref: text("ref").notNull(),
    name: text("name"),
    /** Bounded id of the pipeline that started this one; never its own id. */
    parentRef: text("parent_ref"),
    ...derived,
  },
  (t) => [
    environmentFk("pipeline_environment_fk", t),
    chainIdUnique("pipeline_chain_id_uq", t),
    uniqueIndex("pipeline_key_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.pipelineRef,
    ),
    uniqueIndex("pipeline_ref_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.ref,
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

/** The kinds of a step; `StepDraft["kind"]` of the normalizer. */
export const STEP_KINDS = [
  "parse",
  "chunk",
  "embed",
  "upsert",
  "delete",
  "run",
  "document",
  "data-write",
  "generic",
] as const;

/** One step span (`ctxflow.step.name`, `ingest.*`, `data.write`), also when it failed. Per-trace row. */
export const step = pgTable(
  "step",
  {
    id: id(),
    ...chainKey,
    traceRef: text("trace_ref").notNull(),
    spanRef: text("span_ref").notNull(),
    /** `ctxflow.step.name`, else the span name (`ingest.chunk`, `data.write`...). */
    name: text("name").notNull(),
    /**
     * What kind of span the step is: an `ingest.*` span (`parse`, `chunk`, `embed`, `upsert`, `delete`,
     * `run`, `document`), a record write (`data-write`) or any other step (`generic`). Not part of the
     * name: a step can be renamed with `ctxflow.step.name`. A run of a trace needs an ingest kind.
     */
    kind: text("kind", { enum: STEP_KINDS }).notNull().default("generic"),
    status: text("status", { enum: ["ok", "failed"] }).notNull(),
    /** `ctxflow.step.attempt` (from 1); null when the step does not say it. */
    attempt: integer("attempt"),
    startedAt: timestamp("started_at", { withTimezone: true }).notNull(),
    /** Null when the span has no end time. */
    endedAt: timestamp("ended_at", { withTimezone: true }),
    serviceName: text("service_name"),
    /** The pipeline run it belongs to, from the keys of its own span; null without them. */
    pipelineId: bigint("pipeline_id", { mode: "number" }),
    /** Span of the nearest step above this one in the same trace; no FK (steps are rebuilt by trace). */
    parentSpanRef: text("parent_span_ref"),
    /** C1 and C2 keys of an ingest span as they arrived; for a generic step `truncated` and `ignored` (the parallel lists left out). */
    declared: jsonb("declared").$type<StepDeclared>(),
    ...derived,
    ...perTraceEvidence,
  },
  (t) => [
    environmentFk("step_environment_fk", t),
    chainIdUnique("step_chain_id_uq", t),
    parentFk("step_pipeline_fk", t, t.pipelineId, pipeline),
    check("step_status_ck", sql`${t.status} in ('ok', 'failed')`),
    check(
      "step_kind_ck",
      sql`${t.kind} in ('parse', 'chunk', 'embed', 'upsert', 'delete', 'run', 'document', 'data-write', 'generic')`,
    ),
    index("step_pipeline_idx")
      .on(t.pipelineId)
      .where(sql`${t.pipelineId} is not null`),
    // Serves `step_superseded` and `step_omission`: the attempts of a step (same pipeline and name).
    index("step_pipeline_name_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.pipelineId,
      t.name,
    ),
    // Serves the list of runs: steps of an environment by start time.
    index("step_started_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.startedAt,
    ),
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
    /** `matched`: a side is a plain value (7-2b); `confidence` of `derived` is the provenance of the row. */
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
