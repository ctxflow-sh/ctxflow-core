import {
  bigint,
  doublePrecision,
  index,
  integer,
  pgTable,
  primaryKey,
  text,
  timestamp,
  uniqueIndex,
} from "drizzle-orm/pg-core";
import { chainKey, environmentFk } from "./agent";

export const spanProjection = pgTable(
  "span_projection",
  {
    id: bigint("id", { mode: "number" })
      .primaryKey()
      .generatedAlwaysAsIdentity(),
    ...chainKey,
    traceId: text("trace_id").notNull(),
    spanId: text("span_id").notNull(),
    traceRef: text("trace_ref").notNull(),
    spanRef: text("span_ref").notNull(),
    parentSpanId: text("parent_span_id"),
    name: text("name").notNull(),
    kind: text("kind").notNull(),
    serviceName: text("service_name"),
    scopeName: text("scope_name"),
    scopeVersion: text("scope_version"),
    startedAt: timestamp("started_at", { withTimezone: true }),
    endedAt: timestamp("ended_at", { withTimezone: true }),
    receivedAt: timestamp("received_at", { withTimezone: true }).notNull(),
    durationMs: doublePrecision("duration_ms"),
    status: text("status").notNull(),
    seq: bigint("seq", { mode: "number" }).notNull(),
    // Safe facts of an incoming request, kept for SERVER spans only (see `requestOf`).
    httpMethod: text("http_method"),
    httpTarget: text("http_target"),
    httpStatusCode: integer("http_status_code"),
    mcpMethod: text("mcp_method"),
    mcpTool: text("mcp_tool"),
  },
  (t) => [
    environmentFk("span_projection_environment_fk", t).onDelete("cascade"),
    uniqueIndex("span_projection_identity_uq").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceId,
      t.spanId,
    ),
    index("span_projection_received_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.receivedAt,
      t.id,
    ),
    index("span_projection_trace_ref_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceRef,
    ),
    index("span_projection_service_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.serviceName,
      t.receivedAt,
    ),
    index("span_projection_status_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.status,
      t.receivedAt,
    ),
  ],
);
export const spanProjectionCursor = pgTable(
  "span_projection_cursor",
  {
    ...chainKey,
    lastSeq: bigint("last_seq", { mode: "number" }).notNull().default(0),
    attemptedAt: timestamp("attempted_at", { withTimezone: true }),
    updatedAt: timestamp("updated_at", { withTimezone: true })
      .notNull()
      .defaultNow(),
  },
  (t) => [
    primaryKey({ columns: [t.tenantId, t.projectId, t.environmentId] }),
    environmentFk("span_projection_cursor_environment_fk", t).onDelete(
      "cascade",
    ),
  ],
);
