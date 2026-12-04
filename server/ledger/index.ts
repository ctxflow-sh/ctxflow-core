/**
 * Evidence ledger (M05 T9, ADR-007). The only module that writes or reads evidence rows, so a
 * mass store can replace Postgres behind `appendSpans` and `verifyChain` later. Appends are
 * serialized per chain (tenant, project, environment) by a row lock on the chain head.
 */
import { and, asc, eq, gt, inArray, sql } from "drizzle-orm";
import { z } from "zod";
import { evidenceChainHead, evidenceEvent } from "../db/schema";
import { withTenant, type TenantTx } from "../utils/tenant";
import {
  canonicalJson,
  chainHash,
  envelopeCanonical,
  jsonValueSchema,
  sha256Hex,
  type JsonValue,
} from "./canonical";

export { type JsonValue } from "./canonical";

/** Chain identity: where evidence is appended and read. */
export interface LedgerContext {
  tenantId: string;
  projectId: string;
  environmentId: string;
}

/** One span; `resource` and `scope` index into the batch lists. `span` holds its ids and times. */
interface LedgerSpan {
  resource: number;
  scope: number;
  span: JsonValue;
}

/** What one request appends: distinct resources and scopes, and the spans that reference them. */
export interface LedgerBatch {
  resources: readonly JsonValue[];
  scopes: readonly JsonValue[];
  spans: readonly LedgerSpan[];
}

/**
 * Result of {@link verifyChain}: the chain length and head hash, or the first row that fails.
 *
 * @public Return type of the ledger verifier API.
 */
export type ChainVerification =
  | { ok: true; length: number; headHash: string | null }
  | { ok: false; seq: number; reason: string };

/** The batch is too big to append (canonical size above {@link MAX_BATCH_CANONICAL_BYTES}). */
export class LedgerLimitError extends Error {}

/** Cap on the canonical JSON of one append, so one request cannot hold the chain lock for long. */
const MAX_BATCH_CANONICAL_BYTES = 16 * 1024 * 1024;

type EventKind = "span" | "resource" | "scope";

/** Rows per INSERT statement (14 columns each, far below the 65534 parameter limit). */
const INSERT_BATCH = 500;
/** Rows per read page of `verifyChain`. */
const READ_PAGE = 1000;

/** A payload serialized and hashed, ready to get a seq. Built before any lock is taken. */
interface PreparedEvent {
  kind: EventKind;
  payload: JsonValue;
  canonical: string;
  contentHash: string;
  traceId: string | null;
  spanId: string | null;
  eventTime: Date | null;
}

const spanPayloadSchema = z.object({
  resource_hash: z.string(),
  scope_hash: z.string(),
  span: z.object({
    traceId: z.string(),
    spanId: z.string(),
    startTimeUnixNano: z.string().regex(/^\d+$/),
  }),
});

/** Columns of an event that are derived from its payload (and so must match it). */
function indexColumns(
  kind: EventKind,
  payload: JsonValue,
): Pick<PreparedEvent, "traceId" | "spanId" | "eventTime"> | null {
  if (kind !== "span") return { traceId: null, spanId: null, eventTime: null };
  const parsed = spanPayloadSchema.safeParse(payload);
  if (!parsed.success) return null;
  const { traceId, spanId, startTimeUnixNano } = parsed.data.span;
  const ms = Number(BigInt(startTimeUnixNano) / BigInt(1_000_000));
  return { traceId, spanId, eventTime: ms > 0 ? new Date(ms) : null };
}

function prepareEvent(kind: EventKind, payload: JsonValue): PreparedEvent {
  const canonical = canonicalJson(payload);
  const columns = indexColumns(kind, payload);
  if (columns === null) throw new Error("ledger: span payload has no ids");
  return {
    kind,
    payload,
    canonical,
    contentHash: sha256Hex(canonical),
    ...columns,
  };
}

/** Prepares each payload and keeps one event per distinct `contentHash`; returns the old-to-new index map. */
function dedupe(
  kind: EventKind,
  payloads: readonly JsonValue[],
): { events: PreparedEvent[]; remap: number[] } {
  const events: PreparedEvent[] = [];
  const byHash = new Map<string, number>();
  const remap = payloads.map((payload) => {
    const event = prepareEvent(kind, payload);
    const found = byHash.get(event.contentHash);
    if (found !== undefined) return found;
    events.push(event);
    byHash.set(event.contentHash, events.length - 1);
    return events.length - 1;
  });
  return { events, remap };
}

/**
 * Serializes and hashes a batch: resource events, scope events, then span events. Equal
 * resources and scopes (same content hash) become one event. Pure.
 */
function prepare(batch: LedgerBatch): {
  resources: PreparedEvent[];
  scopes: PreparedEvent[];
  spans: PreparedEvent[];
} {
  const { events: resources, remap: resourceMap } = dedupe(
    "resource",
    batch.resources,
  );
  const { events: scopes, remap: scopeMap } = dedupe("scope", batch.scopes);
  const spans = batch.spans.map((s) => {
    const resource = resources[resourceMap[s.resource] ?? -1];
    const scope = scopes[scopeMap[s.scope] ?? -1];
    if (resource === undefined || scope === undefined) {
      throw new Error("ledger: span references a missing resource or scope");
    }
    return prepareEvent("span", {
      resource_hash: resource.contentHash,
      scope_hash: scope.contentHash,
      span: s.span,
    });
  });
  let bytes = 0;
  for (const e of [...resources, ...scopes, ...spans]) {
    bytes += Buffer.byteLength(e.canonical);
    if (bytes > MAX_BATCH_CANONICAL_BYTES) {
      throw new LedgerLimitError("batch is too large");
    }
  }
  return { resources, scopes, spans };
}

/**
 * Work that must commit with an append (or roll it back by throwing), on the same transaction:
 * `spanSeqs[i]` is the `seq` given to `batch.spans[i]`. It must not write evidence.
 */
export interface AppendInfo {
  previousHeadSeq: number;
  headSeq: number;
}

export type AppendHook = (
  tx: TenantTx,
  spanSeqs: readonly number[],
  info: AppendInfo,
) => Promise<void>;

/** Run append hooks in order within the same transaction. */
export function composeAppendHooks(
  ...hooks: (AppendHook | undefined)[]
): AppendHook {
  return async (tx, seqs, info) => {
    for (const hook of hooks) if (hook) await hook(tx, seqs, info);
  };
}

/**
 * Appends a batch to the chain in one transaction: the resource and scope events that the chain
 * does not hold yet (looked up by content hash), then the spans. Serialization and hashing of
 * payloads happen before the chain lock; under the lock only seq, time and the chain hash are
 * added. `onAppend` runs last, in the same transaction. Returns the number of events appended
 * and the new head seq. A failed call appends nothing.
 */
export function appendSpans(
  ctx: LedgerContext,
  batch: LedgerBatch,
  onAppend?: AppendHook,
): Promise<{ appended: number; headSeq: number }> {
  const prepared = prepare(batch);
  return withTenant(
    ctx,
    async (tx) => {
      const head = await lockHead(tx, ctx);
      const known = await knownContent(tx, ctx, [
        ...prepared.resources,
        ...prepared.scopes,
      ]);
      const events = [
        ...prepared.resources.filter((e) => !known.has(e.contentHash)),
        ...prepared.scopes.filter((e) => !known.has(e.contentHash)),
        ...prepared.spans,
      ];
      const receivedAt = new Date();
      let seq = head.seq;
      let prevHash = head.hash;
      const rows: (typeof evidenceEvent.$inferInsert)[] = [];
      for (const e of events) {
        seq += 1;
        const hash = chainHash(
          prevHash,
          envelopeCanonical(
            { ...ctx, seq, kind: e.kind, receivedAt: receivedAt.toISOString() },
            e.canonical,
          ),
        );
        rows.push({
          tenantId: ctx.tenantId,
          projectId: ctx.projectId,
          environmentId: ctx.environmentId,
          seq,
          kind: e.kind,
          receivedAt,
          eventTime: e.eventTime,
          traceId: e.traceId,
          spanId: e.spanId,
          contentHash: e.contentHash,
          payload: e.payload,
          hash,
          prevHash,
        });
        prevHash = hash;
      }
      for (let i = 0; i < rows.length; i += INSERT_BATCH) {
        await tx.insert(evidenceEvent).values(rows.slice(i, i + INSERT_BATCH));
      }
      if (rows.length > 0) {
        await tx
          .update(evidenceChainHead)
          .set({ seq, hash: prevHash })
          .where(chainFilter(ctx));
      }
      if (onAppend !== undefined) {
        // Spans are the last events of the batch, in batch order.
        const first = seq - prepared.spans.length + 1;
        await onAppend(
          tx,
          prepared.spans.map((_, i) => first + i),
          { previousHeadSeq: head.seq, headSeq: seq },
        );
      }
      return { appended: rows.length, headSeq: seq };
    },
    { projectId: ctx.projectId },
  );
}

/** Most spans {@link traceSpanTree} reads of one trace. */
const MAX_TRACE_SPANS = 50_000;

/** A span of a trace: its parent (`""` for a root) and whether it carries one of the marks. */
export interface TraceSpanNode {
  parent: string;
  marked: boolean;
}

/**
 * Every span of a trace with its parent, read on `tx` (inside the caller's `withTenant` /
 * `withEnvironment`), by the chain-trace index. A span is `marked` when one of its attributes is
 * a string `key` with one of the `values` of a mark. At most {@link MAX_TRACE_SPANS}.
 */
export async function traceSpanTree(
  tx: TenantTx,
  ctx: LedgerContext,
  traceId: string,
  marks: readonly { key: string; values: readonly string[] }[],
): Promise<Map<string, TraceSpanNode>> {
  const pairs = marks.flatMap((m) => m.values.map((v) => `${m.key}=${v}`));
  const rows = await tx
    .select({
      spanId: evidenceEvent.spanId,
      parent: sql<string>`coalesce(${evidenceEvent.payload} -> 'span' ->> 'parentSpanId', '')`,
      marked: sql<boolean>`exists (select 1
        from jsonb_array_elements(${evidenceEvent.payload} -> 'span' -> 'attributes') a
        where (a ->> 'key') || '=' || (a -> 'value' ->> 'stringValue')
              = any (${sql.param(pairs)}::text[]))`,
    })
    .from(evidenceEvent)
    .where(
      and(
        chainFilterEvent(ctx),
        eq(evidenceEvent.traceId, traceId),
        eq(evidenceEvent.kind, "span"),
      ),
    )
    .orderBy(asc(evidenceEvent.seq))
    .limit(MAX_TRACE_SPANS);
  return new Map(
    rows.flatMap((r) =>
      r.spanId === null
        ? []
        : [[r.spanId, { parent: r.parent, marked: r.marked }]],
    ),
  );
}

type EvidenceRow = typeof evidenceEvent.$inferSelect;

/** Where `verifyChain` stands: the next seq, the hash of the last good row, the stored content seen. */
interface VerifyState {
  expectedSeq: number;
  prevHash: string | null;
  seen: { resource: Set<string>; scope: Set<string> };
}

/** Checks one row against `state`; returns the failure, or null and moves `state` past the row. */
function verifyRow(
  ctx: LedgerContext,
  row: EvidenceRow,
  state: VerifyState,
): ChainVerification | null {
  const bad = (reason: string): ChainVerification => ({
    ok: false,
    seq: row.seq,
    reason,
  });
  if (row.seq !== state.expectedSeq) {
    return { ok: false, seq: state.expectedSeq, reason: "gap in seq" };
  }
  if (row.prevHash !== state.prevHash) return bad("prev_hash mismatch");
  if (row.kind !== "span" && row.kind !== "resource" && row.kind !== "scope") {
    return bad("unknown kind");
  }
  const payload = jsonValueSchema.safeParse(row.payload);
  if (!payload.success) return bad("payload is not JSON");
  const canonical = canonicalJson(payload.data);
  const hash = chainHash(
    state.prevHash,
    envelopeCanonical(
      {
        ...ctx,
        seq: row.seq,
        kind: row.kind,
        receivedAt: row.receivedAt.toISOString(),
      },
      canonical,
    ),
  );
  if (hash !== row.hash) return bad("hash mismatch");
  if (sha256Hex(canonical) !== row.contentHash) {
    return bad("content_hash mismatch");
  }
  const columns = indexColumns(row.kind, payload.data);
  if (
    columns === null ||
    columns.traceId !== row.traceId ||
    columns.spanId !== row.spanId ||
    columns.eventTime?.getTime() !== row.eventTime?.getTime()
  ) {
    return bad("indexed columns do not match the payload");
  }
  if (row.kind === "span") {
    const refs = spanPayloadSchema.parse(payload.data);
    if (
      !state.seen.resource.has(refs.resource_hash) ||
      !state.seen.scope.has(refs.scope_hash)
    ) {
      return bad("span references a missing resource or scope");
    }
  } else {
    state.seen[row.kind].add(row.contentHash);
  }
  state.prevHash = row.hash;
  state.expectedSeq += 1;
  return null;
}

/**
 * Recomputes the whole chain and compares it with what is stored, in one consistent snapshot
 * (so concurrent appends never show as a mismatch): gapless `seq` from 1, `prev_hash` links,
 * every `hash` over the envelope (so `kind` and `received_at` are bound), the columns derived
 * from the payload (`trace_id`, `span_id`, `event_time`, `content_hash`), that every span
 * references a resource and a scope stored earlier, and the chain head. Read-only.
 *
 * @public Integrity verifier of the ledger API; no caller yet.
 */
export function verifyChain(ctx: LedgerContext): Promise<ChainVerification> {
  return withTenant(
    ctx,
    async (tx): Promise<ChainVerification> => {
      const state: VerifyState = {
        expectedSeq: 1,
        prevHash: null,
        seen: { resource: new Set(), scope: new Set() },
      };
      for (;;) {
        const page = await tx
          .select()
          .from(evidenceEvent)
          .where(
            and(
              chainFilterEvent(ctx),
              gt(evidenceEvent.seq, state.expectedSeq - 1),
            ),
          )
          .orderBy(asc(evidenceEvent.seq))
          .limit(READ_PAGE);
        if (page.length === 0) break;
        for (const row of page) {
          const failure = verifyRow(ctx, row, state);
          if (failure !== null) return failure;
        }
      }
      const [head] = await tx
        .select()
        .from(evidenceChainHead)
        .where(chainFilter(ctx));
      const length = state.expectedSeq - 1;
      if (
        (head?.seq ?? 0) !== length ||
        (head?.hash ?? null) !== state.prevHash
      ) {
        return { ok: false, seq: length, reason: "chain head mismatch" };
      }
      return { ok: true, length, headHash: state.prevHash };
    },
    { projectId: ctx.projectId, snapshot: true },
  );
}

/** Content hashes of the given resource and scope events that the chain already holds. */
async function knownContent(
  tx: TenantTx,
  ctx: LedgerContext,
  events: readonly PreparedEvent[],
): Promise<Set<string>> {
  if (events.length === 0) return new Set();
  const rows = await tx
    .select({ contentHash: evidenceEvent.contentHash })
    .from(evidenceEvent)
    .where(
      and(
        chainFilterEvent(ctx),
        inArray(evidenceEvent.kind, ["resource", "scope"]),
        inArray(
          evidenceEvent.contentHash,
          events.map((e) => e.contentHash),
        ),
      ),
    );
  return new Set(rows.map((r) => r.contentHash));
}

/** Creates the chain head when missing, then locks it until the transaction ends. */
async function lockHead(
  tx: TenantTx,
  ctx: LedgerContext,
): Promise<{ seq: number; hash: string | null }> {
  await tx
    .insert(evidenceChainHead)
    .values({
      tenantId: ctx.tenantId,
      projectId: ctx.projectId,
      environmentId: ctx.environmentId,
      seq: 0,
      hash: null,
    })
    .onConflictDoNothing();
  const [head] = await tx
    .select({ seq: evidenceChainHead.seq, hash: evidenceChainHead.hash })
    .from(evidenceChainHead)
    .where(chainFilter(ctx))
    .for("update");
  if (head === undefined) throw new Error("ledger: chain head not visible");
  return head;
}

function chainFilter(ctx: LedgerContext) {
  return and(
    eq(evidenceChainHead.tenantId, ctx.tenantId),
    eq(evidenceChainHead.projectId, ctx.projectId),
    eq(evidenceChainHead.environmentId, ctx.environmentId),
  );
}

function chainFilterEvent(ctx: LedgerContext) {
  return and(
    eq(evidenceEvent.tenantId, ctx.tenantId),
    eq(evidenceEvent.projectId, ctx.projectId),
    eq(evidenceEvent.environmentId, ctx.environmentId),
  );
}
