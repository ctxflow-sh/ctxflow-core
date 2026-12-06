import { sql } from "drizzle-orm";
import {
  bigint,
  boolean,
  check,
  foreignKey,
  index,
  integer,
  pgTable,
  text,
  timestamp,
} from "drizzle-orm/pg-core";
import { environment } from "./tenancy";

/**
 * Text of the spans (ADR-014, M13 T13): the content attributes that the project lets in («Store
 * text», on by default) are kept here, apart from the evidence ledger, so they can be deleted when
 * they expire without touching the hash chain. The ledger keeps the span without them (and the
 * hashes, ids and every other attribute). One row per content attribute of a span, its events, its
 * links or its status message, keyed by the chain, the ledger `seq` of the span and the location.
 *
 * A row outlives its text: when the retention of the project passes, the sweep sets `value` to
 * null and `expired_at`, so the reader can say "expired" instead of "never sent". RLS (tenant AND
 * project, FORCE) lives in migration 0041_span_text.sql, NOT here.
 */
export const spanText = pgTable(
  "span_text",
  {
    id: bigint("id", { mode: "number" })
      .primaryKey()
      .generatedAlwaysAsIdentity(),
    tenantId: text("tenant_id").notNull(),
    projectId: text("project_id").notNull(),
    environmentId: text("environment_id").notNull(),
    /** `evidence_event.seq` of the span the text came with (same chain). */
    seq: bigint("seq", { mode: "number" }).notNull(),
    traceId: text("trace_id").notNull(),
    spanId: text("span_id").notNull(),
    /** Start of the span (from its `startTimeUnixNano`); null when it did not say. Orders the spans of a turn. */
    startedAt: timestamp("started_at", { withTimezone: true }),
    /** `span` (its attributes), `event`, `link` or `status` (the status message). */
    location: text("location").notNull(),
    /** Index of the event or link; 0 for `span` and `status`. */
    position: integer("position").notNull(),
    /** Top-level attribute key as sent (`status.message` for the status). */
    key: text("key").notNull(),
    /** The text (a string value as is, any other value as JSON); null when expired or over the span cap. */
    value: text("value"),
    /** Size of the value as received, in UTF-8 bytes. */
    bytes: integer("bytes").notNull(),
    /** True when `value` holds only the first bytes (attribute cap) or nothing (span cap). */
    truncated: boolean("truncated").notNull().default(false),
    /**
     * On the `ctxflow.text.omitted` row of a span (texts left out by the row caps): the keys a turn
     * would show among them (role keys, item texts, the status message). Null on other rows.
     */
    omittedKeys: text("omitted_keys").array(),
    receivedAt: timestamp("received_at", { withTimezone: true })
      .defaultNow()
      .notNull(),
    /** When the sweep deleted the text (retention of the project). */
    expiredAt: timestamp("expired_at", { withTimezone: true }),
  },
  (t) => [
    foreignKey({
      columns: [t.tenantId, t.projectId, t.environmentId],
      foreignColumns: [
        environment.tenantId,
        environment.projectId,
        environment.id,
      ],
      name: "span_text_environment_fk",
    }).onDelete("cascade"),
    index("span_text_span_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.traceId,
      t.spanId,
    ),
    // Keyset paging of the export: rows of an environment by id.
    index("span_text_export_idx").on(
      t.tenantId,
      t.projectId,
      t.environmentId,
      t.id,
    ),
    // The sweep: live text of a project by age.
    index("span_text_live_idx")
      .on(t.tenantId, t.projectId, t.receivedAt)
      .where(sql`${t.value} is not null`),
    check(
      "span_text_location_ck",
      sql`${t.location} in ('span', 'event', 'link', 'status')`,
    ),
    check(
      "span_text_state_ck",
      sql`${t.value} is not null or ${t.expiredAt} is not null or ${t.truncated}`,
    ),
    check("span_text_bytes_ck", sql`${t.bytes} >= 0 and ${t.position} >= 0`),
  ],
);
