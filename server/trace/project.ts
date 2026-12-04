import { and, eq, inArray, sql } from "drizzle-orm";
import {
  evidenceEvent,
  spanProjection,
  spanProjectionCursor,
} from "../db/schema";
import type { AppendHook, AppendInfo, LedgerContext } from "../ledger";
import {
  Attributes,
  resourcePayloadSchema,
  scopePayloadSchema,
  spanEventSchema,
} from "../normalize/types";
import { spanLinkOf } from "./refs";
import { requestOf } from "./request";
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
    eq(spanProjectionCursor.tenantId, c.tenantId),
    eq(spanProjectionCursor.projectId, c.projectId),
    eq(spanProjectionCursor.environmentId, c.environmentId),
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
/** Project safe span metadata, keeping the latest receipt for each span. */
export async function projectEvents(
  tx: TenantTx,
  chain: LedgerContext,
  events: Event[],
) {
  const spans = events
    .filter((e) => e.kind === "span")
    .map((e) => ({ event: e, payload: spanEventSchema.parse(e.payload) }));
  if (!spans.length) return;
  const hashes = [
    ...new Set(
      spans.flatMap((s) => [s.payload.resource_hash, s.payload.scope_hash]),
    ),
  ];
  const related = await tx
    .select()
    .from(evidenceEvent)
    .where(
      and(
        chainEvents(chain),
        inArray(evidenceEvent.kind, ["resource", "scope"]),
        inArray(evidenceEvent.contentHash, hashes),
      ),
    );
  const resources = new Map(
    related
      .filter((r) => r.kind === "resource")
      .map((r) => [r.contentHash, resourcePayloadSchema.parse(r.payload)]),
  );
  const scopes = new Map(
    related
      .filter((r) => r.kind === "scope")
      .map((r) => [r.contentHash, scopePayloadSchema.parse(r.payload)]),
  );
  const latest = new Map<string, typeof spanProjection.$inferInsert>();
  for (const { event, payload } of spans) {
    const resource = resources.get(payload.resource_hash),
      scope = scopes.get(payload.scope_hash),
      s = payload.span;
    if (!resource || !scope)
      throw new Error("trace projection: missing metadata");
    const kind =
      ["unspecified", "internal", "server", "client", "producer", "consumer"][
        s.kind
      ] ?? "unspecified";
    const row: typeof spanProjection.$inferInsert = {
      ...chain,
      traceId: s.traceId,
      spanId: s.spanId,
      ...spanLinkOf(chain.environmentId, s.traceId, s.spanId),
      parentSpanId: s.parentSpanId || null,
      name: s.name,
      kind,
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
      ...requestOf(kind, s.name, new Attributes(s.attributes)),
    };
    const key = `${s.traceId}:${s.spanId}`;
    if ((latest.get(key)?.seq ?? -1) < event.seq) latest.set(key, row);
  }
  const rows = [...latest.values()];
  for (let i = 0; i < rows.length; i += 200)
    await tx
      .insert(spanProjection)
      .values(rows.slice(i, i + 200))
      .onConflictDoUpdate({
        target: [
          spanProjection.tenantId,
          spanProjection.projectId,
          spanProjection.environmentId,
          spanProjection.traceId,
          spanProjection.spanId,
        ],
        set: {
          traceRef: sql`excluded.trace_ref`,
          spanRef: sql`excluded.span_ref`,
          parentSpanId: sql`excluded.parent_span_id`,
          name: sql`excluded.name`,
          kind: sql`excluded.kind`,
          serviceName: sql`excluded.service_name`,
          scopeName: sql`excluded.scope_name`,
          scopeVersion: sql`excluded.scope_version`,
          startedAt: sql`excluded.started_at`,
          endedAt: sql`excluded.ended_at`,
          receivedAt: sql`excluded.received_at`,
          durationMs: sql`excluded.duration_ms`,
          status: sql`excluded.status`,
          seq: sql`excluded.seq`,
          httpMethod: sql`excluded.http_method`,
          httpTarget: sql`excluded.http_target`,
          httpStatusCode: sql`excluded.http_status_code`,
          mcpMethod: sql`excluded.mcp_method`,
          mcpTool: sql`excluded.mcp_tool`,
        },
        // Equal seq: the same event projected again (a cursor reset) refreshes its row.
        setWhere: sql`${spanProjection.seq} <= excluded.seq`,
      });
}
/** Build the atomic append hook for a chain's projection and cursor. */
export function projectionHook(chain: LedgerContext): AppendHook {
  return async (tx, seqs, info: AppendInfo) => {
    await tx
      .insert(spanProjectionCursor)
      .values({
        ...chain,
        lastSeq: info.previousHeadSeq === 0 ? info.headSeq : 0,
      })
      .onConflictDoNothing();
    await tx
      .update(spanProjectionCursor)
      .set({ lastSeq: info.headSeq, updatedAt: new Date() })
      .where(
        and(
          chainCursor(chain),
          eq(spanProjectionCursor.lastSeq, info.previousHeadSeq),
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
