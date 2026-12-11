import { sql } from "drizzle-orm";
import {
  bigint,
  check,
  index,
  jsonb,
  pgTable,
  primaryKey,
  text,
  timestamp,
  uniqueIndex,
} from "drizzle-orm/pg-core";
import { environmentFk } from "./chain";
import { project } from "./tenancy";

/**
 * Erasure of an end user's data by `user.id` (ADR-021). One row per request. Written ONLY
 * by the SECURITY DEFINER functions of migration 0079 (`ctxflow_erasure_request`, `_cancel`,
 * `_step`, `_finish`); the app role can only read it, and `requested_at` is the server clock, so
 * the 7-day grace cannot be shortened from the app. `user_ref` is kept only while the request is pending: cancelling or finishing it clears it.
 */
export const endUserErasure = pgTable(
  "end_user_erasure",
  {
    id: text("id").primaryKey(),
    tenantId: text("tenant_id").notNull(),
    projectId: text("project_id")
      .notNull()
      .references(() => project.id, { onDelete: "cascade" }),
    /** The `user.id` as received; null once the request is cancelled or done (nothing keeps the user). */
    userRef: text("user_ref"),
    requestedBy: text("requested_by"),
    requestedAt: timestamp("requested_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
    /** `pending`, `cancelled` or `done`. */
    status: text("status").notNull().default("pending"),
    cancelledAt: timestamp("cancelled_at", { withTimezone: true }),
    cancelledBy: text("cancelled_by"),
    doneAt: timestamp("done_at", { withTimezone: true }),
    /** Rows touched, per kind (`traces`, `spans`, `text`); filled as the erasure runs. */
    counts: jsonb("counts").default({}).notNull(),
  },
  (t) => [
    check(
      "end_user_erasure_status_ck",
      sql`${t.status} in ('pending', 'cancelled', 'done')`,
    ),
    check(
      "end_user_erasure_user_ref_ck",
      sql`(${t.status} = 'pending') = (${t.userRef} is not null)`,
    ),
    uniqueIndex("end_user_erasure_pending_uq")
      .on(t.tenantId, t.projectId, t.userRef)
      .where(sql`${t.status} = 'pending'`),
    index("end_user_erasure_due_idx")
      .on(t.requestedAt)
      .where(sql`${t.status} = 'pending'`),
  ],
);

/**
 * The traces of a pending erasure, per environment: the normalizer and the span projection (append and rebuild)
 * skip them, and the sweep tombstones their ledger rows. Rows exist only while the erasure is
 * pending; written only by the definer functions.
 */
export const endUserErasureTrace = pgTable(
  "end_user_erasure_trace",
  {
    erasureId: text("erasure_id")
      .notNull()
      .references(() => endUserErasure.id, { onDelete: "cascade" }),
    tenantId: text("tenant_id").notNull(),
    projectId: text("project_id").notNull(),
    environmentId: text("environment_id").notNull(),
    traceId: text("trace_id").notNull(),
  },
  (t) => [
    primaryKey({ columns: [t.erasureId, t.environmentId, t.traceId] }),
    environmentFk("end_user_erasure_trace_environment_fk", t).onDelete(
      "cascade",
    ),
    index("end_user_erasure_trace_lookup_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceId,
    ),
  ],
);

/**
 * Lookup of the traces where a span names an end user (ADR-021): one row per (`user.id` or
 * `enduser.id` value, trace, environment), written by `appendSpans` in the append transaction for
 * every span that carries the attribute. Search, erase request and sweep find the traces of a user
 * here, whatever the attribute's position in the trace and whatever the normalizer derived.
 * `first_seq` is the first ledger `seq` that named the user in the trace; retention deletes rows
 * whose trace is cut away (`ctxflow_end_user_trace_trim`). The app role can only insert and read;
 * rows go with their environment (cascade), the trim and the erasure sweep.
 */
export const endUserTrace = pgTable(
  "end_user_trace",
  {
    tenantId: text("tenant_id").notNull(),
    projectId: text("project_id").notNull(),
    environmentId: text("environment_id").notNull(),
    userRef: text("user_ref").notNull(),
    traceId: text("trace_id").notNull(),
    firstSeq: bigint("first_seq", { mode: "number" }).notNull(),
  },
  (t) => [
    // The key starts with (tenant, project, user): it is also the lookup index of a user.
    primaryKey({
      name: "end_user_trace_pk",
      columns: [t.tenantId, t.projectId, t.userRef, t.environmentId, t.traceId],
    }),
    environmentFk("end_user_trace_environment_fk", t).onDelete("cascade"),
    index("end_user_trace_first_seq_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.firstSeq,
    ),
    // Serves the delete of the rows of an erased trace (`ctxflow_erasure_finish`).
    index("end_user_trace_trace_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceId,
    ),
  ],
);
