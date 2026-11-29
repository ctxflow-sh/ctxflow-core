import {
  bigint,
  boolean,
  integer,
  pgView,
  text,
  timestamp,
} from "drizzle-orm/pg-core";
import {
  C4_REASON_CODES,
  C4_VALIDITIES,
  C6_REASON_CODES,
  C6_STATES,
  HASH_ORIGINS,
  LINEAGE_CONFIDENCES,
  OBSERVER_LEVELS,
} from "#shared/lineage";
import { OMISSION_CONFIDENCES } from "#shared/omission-kinds";

/**
 * Read-only view `metric_turn` (migration 0024_metric_views): the union of `metric_m3`,
 * `metric_m4`, `metric_m5` and `metric_m8`, one row per turn and metric with the numerator and
 * denominator it adds. It reads only derived tables and runs with the caller's RLS
 * (`security_invoker`). `.existing()`: the migration creates it. This file lives outside
 * `server/db/schema/` on purpose: drizzle-kit loads that directory and rejects a view it sees twice.
 */
/** Chain key every view has: tenant, project, environment. */
const chainColumns = {
  tenantId: text("tenant_id").notNull(),
  projectId: text("project_id").notNull(),
  environmentId: text("environment_id").notNull(),
};

const columns = {
  ...chainColumns,
  metric: text("metric").notNull(),
  turnId: bigint("turn_id", { mode: "number" }).notNull(),
  agentId: bigint("agent_id", { mode: "number" }),
  occurredAt: timestamp("occurred_at", { withTimezone: true }),
  numerator: bigint("numerator", { mode: "number" }).notNull(),
  denominator: bigint("denominator", { mode: "number" }).notNull(),
};

export const metricTurn = pgView("metric_turn", columns).existing();

/**
 * Read-only view `omission` (migrations 0025_omission_view, 0031_stale_context, 0048_omission_action_turns): one row per (turn, kind, subject) with
 * the reason and the evidence. Same rules as `metricTurn` (derived tables only, `security_invoker`,
 * `.existing()`).
 */
export const omission = pgView("omission", {
  ...chainColumns,
  turnId: bigint("turn_id", { mode: "number" }).notNull(),
  conversationId: bigint("conversation_id", { mode: "number" }),
  agentId: bigint("agent_id", { mode: "number" }),
  occurredAt: timestamp("occurred_at", { withTimezone: true }).notNull(),
  kind: text("kind").notNull(),
  subject: text("subject").notNull(),
  reasonCode: text("reason_code").notNull(),
  reason: text("reason").notNull(),
  toolCallIds: bigint("tool_call_ids", { mode: "number" }).array().notNull(),
  contextItemIds: bigint("context_item_ids", { mode: "number" })
    .array()
    .notNull(),
  usageAssessmentIds: bigint("usage_assessment_ids", { mode: "number" })
    .array()
    .notNull(),
  evidenceIds: bigint("evidence_ids", { mode: "number" }).array().notNull(),
  /** `low` rows (migration 0048) are listed but not counted. */
  confidence: text("confidence", { enum: OMISSION_CONFIDENCES }).notNull(),
}).existing();

/**
 * Read-only view `context_item_lineage` (migrations 0030_lineage_views, 0031_stale_context): one row per context item
 * with the C4 validity and the C6 state at the time of the retrieval, as codes (the text of each
 * code is in `shared/lineage.ts`). `.existing()`, `security_invoker`, derived tables only.
 */
export const contextItemLineage = pgView("context_item_lineage", {
  ...chainColumns,
  turnId: bigint("turn_id", { mode: "number" }).notNull(),
  toolCallId: bigint("tool_call_id", { mode: "number" }).notNull(),
  contextItemId: bigint("context_item_id", { mode: "number" }).notNull(),
  rank: integer("rank").notNull(),
  kind: text("kind").notNull(),
  itemRef: text("item_ref").notNull(),
  t: timestamp("t", { withTimezone: true, mode: "string" }),
  tOrigin: text("t_origin", { enum: ["tool_call", "turn"] }),
  validity: text("validity", { enum: C4_VALIDITIES }).notNull(),
  validityReasonCode: text("validity_reason_code", {
    enum: C4_REASON_CODES,
  }).notNull(),
  sourceState: text("source_state", { enum: C6_STATES }).notNull(),
  sourceReasonCode: text("source_reason_code", {
    enum: C6_REASON_CODES,
  }).notNull(),
  publishedHash: text("published_hash"),
  publishedVersion: text("published_version"),
  publishedLevel: text("published_level", { enum: ["N1", "N2"] }),
  sourceName: text("source_name"),
  hashOrigin: text("hash_origin", { enum: HASH_ORIGINS }),
  confidence: text("confidence", { enum: LINEAGE_CONFIDENCES }).notNull(),
  indexNames: text("index_names").array().notNull(),
  indexEventIds: bigint("index_event_ids", { mode: "number" })
    .array()
    .notNull(),
  sourceEventIds: bigint("source_event_ids", { mode: "number" })
    .array()
    .notNull(),
  indexEvidenceIds: bigint("index_evidence_ids", { mode: "number" })
    .array()
    .notNull(),
  sourceEvidenceIds: bigint("source_evidence_ids", { mode: "number" })
    .array()
    .notNull(),
  /** Newest source event of the item's source (no filter on t); all null = never observed. */
  latestObservedAt: timestamp("latest_observed_at", {
    withTimezone: true,
    mode: "string",
  }),
  latestVersion: text("latest_version"),
  latestHash: text("latest_hash"),
  latestDeleted: boolean("latest_deleted"),
  latestLevel: text("latest_level", { enum: OBSERVER_LEVELS }),
}).existing();
