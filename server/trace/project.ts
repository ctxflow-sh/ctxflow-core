import { and, eq, getTableColumns, inArray, sql } from "drizzle-orm";
import type { PgTable } from "drizzle-orm/pg-core";
import {
  endUserErasureTrace,
  evidenceEvent,
  span,
  spanArtifactPair,
  spanArtifactRef,
  spanChunk,
  spanDocument,
  spanEvent,
  spanLink,
  spanRebuildCursor,
} from "../db/schema";
import {
  latestStoredContent,
  type AppendHook,
  type AppendInfo,
  type LedgerContext,
} from "../ledger";
import {
  Attributes,
  resourcePayloadSchema,
  scopePayloadSchema,
  spanEventSchema,
} from "../normalize/types";
import {
  normalizeSpan,
  spanKindName,
  timestampOf,
  type NormalizedSpan,
} from "./normalize-span";
import { PROJECTION_TAG } from "./projection-tag";
import { conversationRefOf, spanLinkOf } from "./refs";
import type { TenantTx } from "../utils/tenant";

type Event = typeof evidenceEvent.$inferSelect;
/** Restrict evidence to the full environment chain. */
export const chainEvents = (c: LedgerContext) =>
  and(
    eq(evidenceEvent.tenantId, c.tenantId),
    eq(evidenceEvent.projectId, c.projectId),
    eq(evidenceEvent.environmentId, c.environmentId),
  );
/** Restrict projection cursors to the full environment chain. */
export const chainCursor = (c: LedgerContext) =>
  and(
    eq(spanRebuildCursor.tenantId, c.tenantId),
    eq(spanRebuildCursor.projectId, c.projectId),
    eq(spanRebuildCursor.environmentId, c.environmentId),
  );
function duration(start: string, end: string): number | null {
  if (!/^\d+$/.test(start) || !/^\d+$/.test(end)) return null;
  const a = BigInt(start),
    b = BigInt(end),
    delta = b - a;
  if (
    a === BigInt(0) ||
    b === BigInt(0) ||
    delta < BigInt(0) ||
    delta > BigInt(Number.MAX_SAFE_INTEGER)
  )
    return null;
  return Number(delta) / 1e6;
}
/**
 * The span events to project: tombstones (end-user erasure, ADR-021) have no payload, and the
 * traces of a pending erasure stay hidden, so neither the append hook nor the rebuild brings
 * them back.
 */
async function projectable(
  tx: TenantTx,
  chain: LedgerContext,
  events: Event[],
): Promise<Event[]> {
  const live = events.filter((e) => e.kind === "span" && e.redactedAt === null);
  const traceIds = [
    ...new Set(live.flatMap((e) => (e.traceId === null ? [] : [e.traceId]))),
  ];
  if (traceIds.length === 0) return live;
  const erased = new Set(
    (
      await tx
        .select({ traceId: endUserErasureTrace.traceId })
        .from(endUserErasureTrace)
        .where(
          and(
            eq(endUserErasureTrace.tenantId, chain.tenantId),
            eq(endUserErasureTrace.projectId, chain.projectId),
            eq(endUserErasureTrace.environmentId, chain.environmentId),
            inArray(endUserErasureTrace.traceId, traceIds),
          ),
        )
    ).map((r) => r.traceId),
  );
  return live.filter((e) => e.traceId === null || !erased.has(e.traceId));
}
/**
 * Projects the span events: one `span` row per event (per `seq`), with its child rows. Every
 * received span is kept (a duplicate has its own row; each reader picks the latest version inside its own query). The same event
 * projected again (a rebuild, a change of the projection) overwrites its row and replaces its child rows.
 * Returns the number of `span` rows written.
 */
export async function projectEvents(
  tx: TenantTx,
  chain: LedgerContext,
  events: Event[],
): Promise<number> {
  const spans = (await projectable(tx, chain, events)).map((e) => ({
    event: e,
    payload: spanEventSchema.parse(e.payload),
  }));
  if (!spans.length) return 0;
  const [rs, ss] = await Promise.all([
    latestStoredContent(
      tx,
      chain,
      "resource",
      spans.map((s) => s.payload.resource_hash),
    ),
    latestStoredContent(
      tx,
      chain,
      "scope",
      spans.map((s) => s.payload.scope_hash),
    ),
  ]);
  const resources = new Map(
    rs.map((r) => [r.hash, resourcePayloadSchema.parse(r.payload)]),
  );
  const scopes = new Map(
    ss.map((r) => [r.hash, scopePayloadSchema.parse(r.payload)]),
  );
  const entries: Projected[] = spans.map(({ event, payload }) => {
    const resource = resources.get(payload.resource_hash),
      scope = scopes.get(payload.scope_hash),
      s = payload.span;
    if (!resource || !scope)
      throw new Error("trace projection: missing metadata");
    const { columns, ...lists } = normalizeSpan({ span: s, resource, scope });
    const row: typeof span.$inferInsert = {
      ...chain,
      traceId: s.traceId,
      spanId: s.spanId,
      ...spanLinkOf(chain.environmentId, s.traceId, s.spanId),
      parentSpanId: s.parentSpanId || null,
      name: s.name,
      kind: spanKindName(s.kind),
      serviceName:
        new Attributes(resource.attributes).string("service.name") ?? null,
      scopeName: scope.name || null,
      scopeVersion: scope.version || null,
      startedAt: timestampOf(s.startTimeUnixNano),
      endedAt: timestampOf(s.endTimeUnixNano),
      receivedAt: event.receivedAt,
      durationMs: duration(s.startTimeUnixNano, s.endTimeUnixNano),
      status: ["unset", "ok", "error"][s.status.code] ?? "unset",
      seq: event.seq,
      ...columns,
      conversationRef:
        columns.conversationKey === null
          ? null
          : conversationRefOf(chain.environmentId, columns.conversationKey),
    };
    return { row, ...lists };
  });
  for (let i = 0; i < entries.length; i += 200) {
    const batch = entries.slice(i, i + 200);
    const written = await tx
      .insert(span)
      .values(batch.map((e) => e.row))
      .onConflictDoUpdate({
        target: [span.tenantId, span.projectId, span.environmentId, span.seq],
        set: refreshed,
      })
      .returning({ id: span.id, seq: span.seq });
    await replaceLists(tx, chain, batch, written);
  }
  return entries.length;
}
/** Columns a re-projection of a span event refreshes: all but its identity. */
const refreshed = Object.fromEntries(
  Object.entries(getTableColumns(span))
    .filter(
      ([key]) =>
        !["id", "tenantId", "projectId", "environmentId", "seq"].includes(key),
    )
    .map(([key, column]) => [key, sql.raw(`excluded."${column.name}"`)]),
);
/** A span ready to write: its row and the rows of its child tables. */
type Projected = { row: typeof span.$inferInsert } & Omit<
  NormalizedSpan,
  "columns"
>;
/** Rows per insert of a child table. */
const CHILD_BATCH = 1000;
/** Inserts `rows` into `table` in slices. */
async function insertRows<T extends PgTable>(
  tx: TenantTx,
  table: T,
  rows: T["$inferInsert"][],
) {
  for (let i = 0; i < rows.length; i += CHILD_BATCH)
    await tx.insert(table).values(rows.slice(i, i + CHILD_BATCH));
}
/** Replaces the child rows (documents, artifacts, pairs, chunks, links, events) of the span rows that were written. */
async function replaceLists(
  tx: TenantTx,
  chain: LedgerContext,
  batch: Projected[],
  written: { id: number; seq: number }[],
) {
  if (!written.length) return;
  const bySeq = new Map(batch.map((e) => [e.row.seq, e]));
  const ids = written.map((w) => w.id);
  const rowsOf = <T extends object>(pick: (e: Projected) => T[]) =>
    written.flatMap((w) => {
      const entry = bySeq.get(w.seq);
      return (entry === undefined ? [] : pick(entry)).map((v) => ({
        ...chain,
        ...v,
        spanId: w.id,
      }));
    });
  await tx.delete(spanDocument).where(inArray(spanDocument.spanId, ids));
  await tx.delete(spanArtifactRef).where(inArray(spanArtifactRef.spanId, ids));
  await tx
    .delete(spanArtifactPair)
    .where(inArray(spanArtifactPair.spanId, ids));
  await tx.delete(spanChunk).where(inArray(spanChunk.spanId, ids));
  await tx.delete(spanLink).where(inArray(spanLink.spanId, ids));
  await tx.delete(spanEvent).where(inArray(spanEvent.spanId, ids));
  await insertRows(
    tx,
    spanDocument,
    rowsOf((e) => e.documents),
  );
  await insertRows(
    tx,
    spanArtifactRef,
    rowsOf((e) => e.artifactRefs),
  );
  await insertRows(
    tx,
    spanArtifactPair,
    rowsOf((e) => e.artifactPairs),
  );
  await insertRows(
    tx,
    spanChunk,
    rowsOf((e) => e.chunks),
  );
  await insertRows(
    tx,
    spanLink,
    rowsOf((e) => e.links),
  );
  await insertRows(
    tx,
    spanEvent,
    rowsOf((e) => e.events),
  );
}
/** Build the atomic append hook for a chain's projection and cursor. */
export function projectionHook(chain: LedgerContext): AppendHook {
  return async (tx, seqs, info: AppendInfo) => {
    await tx
      .insert(spanRebuildCursor)
      .values({
        ...chain,
        lastSeq: info.previousHeadSeq === 0 ? info.headSeq : 0,
        // A chain that starts here is written whole by this code.
        projectionTag: info.previousHeadSeq === 0 ? PROJECTION_TAG : null,
      })
      .onConflictDoNothing();
    await tx
      .update(spanRebuildCursor)
      .set({ lastSeq: info.headSeq, updatedAt: new Date() })
      .where(
        and(
          chainCursor(chain),
          eq(spanRebuildCursor.lastSeq, info.previousHeadSeq),
        ),
      );
    if (seqs.length) {
      const events: Event[] = [];
      for (let i = 0; i < seqs.length; i += 1000)
        events.push(
          ...(await tx
            .select()
            .from(evidenceEvent)
            .where(
              and(
                chainEvents(chain),
                inArray(evidenceEvent.seq, seqs.slice(i, i + 1000)),
              ),
            )),
        );
      await projectEvents(tx, chain, events);
    }
  };
}
