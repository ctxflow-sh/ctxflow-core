import { and, eq, getTableColumns, inArray, sql } from "drizzle-orm";
import {
  endUserErasureTrace,
  evidenceEvent,
  span,
  spanDocument,
  spanRebuildCursor,
} from "../db/schema";
import {
  latestStoredContent,
  type AppendHook,
  type AppendInfo,
  type LedgerContext,
} from "../ledger";
import { defaultRegistry } from "../normalize/runner";
import {
  Attributes,
  resourcePayloadSchema,
  scopePayloadSchema,
  spanEventSchema,
} from "../normalize/types";
import {
  normalizeSpan,
  spanKindName,
  type SpanDocumentValues,
} from "./normalize-span";
import { spanLinkOf } from "./refs";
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
function time(value: string): Date | null {
  if (!/^\d+$/.test(value)) return null;
  const ms = BigInt(value) / BigInt(1000000);
  if (ms === BigInt(0) || ms > BigInt(8640000000000000)) return null;
  return new Date(Number(ms));
}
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
 * traces of a pending erasure stay hidden, so neither the append hook nor the backfill brings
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
/** Project safe span metadata, keeping the latest receipt for each span. */
export async function projectEvents(
  tx: TenantTx,
  chain: LedgerContext,
  events: Event[],
) {
  const spans = (await projectable(tx, chain, events)).map((e) => ({
    event: e,
    payload: spanEventSchema.parse(e.payload),
  }));
  if (!spans.length) return;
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
  const latest = new Map<
    string,
    { row: typeof span.$inferInsert; documents: SpanDocumentValues[] }
  >();
  for (const { event, payload } of spans) {
    const resource = resources.get(payload.resource_hash),
      scope = scopes.get(payload.scope_hash),
      s = payload.span;
    if (!resource || !scope)
      throw new Error("trace projection: missing metadata");
    const { columns, documents } = normalizeSpan(defaultRegistry, {
      seq: event.seq,
      span: s,
      resource,
      scope,
      receivedAt: event.receivedAt,
    });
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
      startedAt: time(s.startTimeUnixNano),
      endedAt: time(s.endTimeUnixNano),
      receivedAt: event.receivedAt,
      durationMs: duration(s.startTimeUnixNano, s.endTimeUnixNano),
      status: ["unset", "ok", "error"][s.status.code] ?? "unset",
      seq: event.seq,
      ...columns,
    };
    const key = `${s.traceId}:${s.spanId}`;
    if ((latest.get(key)?.row.seq ?? -1) < event.seq)
      latest.set(key, { row, documents });
  }
  const entries = [...latest.values()];
  for (let i = 0; i < entries.length; i += 200) {
    const batch = entries.slice(i, i + 200);
    const written = await tx
      .insert(span)
      .values(batch.map((e) => e.row))
      .onConflictDoUpdate({
        target: [
          span.tenantId,
          span.projectId,
          span.environmentId,
          span.traceId,
          span.spanId,
        ],
        set: refreshed,
        // Equal seq: the same event projected again (a cursor reset) refreshes its row.
        setWhere: sql`${span.seq} <= excluded.seq`,
      })
      .returning({ id: span.id, traceId: span.traceId, spanId: span.spanId });
    await replaceDocuments(tx, chain, batch, written);
  }
}
/** Columns a re-projection of a span refreshes: all but its identity. */
const refreshed = Object.fromEntries(
  Object.entries(getTableColumns(span))
    .filter(
      ([key]) =>
        ![
          "id",
          "tenantId",
          "projectId",
          "environmentId",
          "traceId",
          "spanId",
        ].includes(key),
    )
    .map(([key, column]) => [key, sql.raw(`excluded."${column.name}"`)]),
);
/**
 * Replaces the documents of the spans that were written (a span kept as it was, because a newer
 * receipt holds its row, keeps its documents too).
 */
async function replaceDocuments(
  tx: TenantTx,
  chain: LedgerContext,
  batch: { row: typeof span.$inferInsert; documents: SpanDocumentValues[] }[],
  written: { id: number; traceId: string; spanId: string }[],
) {
  if (!written.length) return;
  const documents = new Map(
    batch.map((e) => [`${e.row.traceId}:${e.row.spanId}`, e.documents]),
  );
  await tx.delete(spanDocument).where(
    inArray(
      spanDocument.spanId,
      written.map((w) => w.id),
    ),
  );
  const rows = written.flatMap((w) =>
    (documents.get(`${w.traceId}:${w.spanId}`) ?? []).map((d) => ({
      ...chain,
      ...d,
      spanId: w.id,
    })),
  );
  for (let i = 0; i < rows.length; i += 1000)
    await tx.insert(spanDocument).values(rows.slice(i, i + 1000));
}
/** Build the atomic append hook for a chain's projection and cursor. */
export function projectionHook(chain: LedgerContext): AppendHook {
  return async (tx, seqs, info: AppendInfo) => {
    await tx
      .insert(spanRebuildCursor)
      .values({
        ...chain,
        lastSeq: info.previousHeadSeq === 0 ? info.headSeq : 0,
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
