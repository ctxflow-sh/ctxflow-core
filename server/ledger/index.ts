/**
 * Evidence ledger (M05 T9, ADR-007). The only module that writes or reads evidence rows, so a
 * mass store can replace Postgres behind `appendSpans` and `verifyChain` later. Appends are
 * serialized per chain (tenant, project, environment) by a row lock on the chain head.
 *
 * Retention (ADR-021) deletes a prefix of a chain (`server/retention/ledger.ts`) and stores the
 * floor (`evidence_chain_floor`); `verifyChain` starts there. Resources and scopes are stored once
 * per UTC day (see `knownContent`), so a prefix cut at a day boundary keeps every remaining span
 * next to its resource and scope.
 */
import { and, asc, eq, gt, isNull, sql } from "drizzle-orm";
import { z } from "zod";
import {
  endUserTrace,
  evidenceChainFloor,
  evidenceChainHead,
  evidenceEvent,
} from "../db/schema";
import { countSpans } from "../limits/usage";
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
  | {
      ok: true;
      length: number;
      headHash: string | null;
      /** `seq` of the floor a retention cut stored (ADR-021); null for a chain never cut. */
      floor: number | null;
    }
  | { ok: false; seq: number; reason: string };

/** The batch is too big to append (canonical size above {@link MAX_BATCH_CANONICAL_BYTES}). */
export class LedgerLimitError extends Error {}

/** Cap on the canonical JSON of one append, so one request cannot hold the chain lock for long. */
const MAX_BATCH_CANONICAL_BYTES = 16 * 1024 * 1024;

type EventKind = "span" | "resource" | "scope";

/** Rows per INSERT statement (14 columns each, far below the 65534 parameter limit). */
const INSERT_BATCH = 500;
/** Start of the UTC day of `at`. */
function utcDayStart(at: Date): Date {
  return new Date(
    Date.UTC(at.getUTCFullYear(), at.getUTCMonth(), at.getUTCDate()),
  );
}

/**
 * Payload of a tombstone (end-user erasure, ADR-021): what the database writes in place of the
 * payload of a span row (`ctxflow_erasure_step`, migration 0079). Never a hash input again: the
 * row is verified by its stored `hash`.
 */
export const TOMBSTONE_PAYLOAD = { redacted: true } as const;

const spanAttributesSchema = z.object({
  span: z.object({
    attributes: z
      .array(z.object({ key: z.string(), value: z.unknown() }))
      .optional(),
  }),
});
const stringValueSchema = z.object({ stringValue: z.string() });

/** Attributes that name an end user (ADR-021): the lookup of `end_user_trace` is made from them. */
const END_USER_KEYS: ReadonlySet<string> = new Set(["user.id", "enduser.id"]);
/** Longest user id the lookup keeps (the erasure search takes ids up to the same size). */
const MAX_END_USER_BYTES = 1024;

/**
 * Lookup rows of the spans of a batch: one per (user id, trace), with the first `seq` of the batch
 * that names the user in the trace. Reads only the span attributes `user.id` and `enduser.id`
 * (string values); an empty batch result costs nothing. `firstSeq` is the `seq` of `spans[0]`.
 */
function endUserRows(
  ctx: LedgerContext,
  spans: readonly PreparedEvent[],
  firstSeq: number,
): (typeof endUserTrace.$inferInsert)[] {
  const rows = new Map<string, typeof endUserTrace.$inferInsert>();
  spans.forEach((event, i) => {
    // Cheap test on the canonical text first: most spans name no user.
    if (
      event.traceId === null ||
      !(
        event.canonical.includes('"user.id"') ||
        event.canonical.includes('"enduser.id"')
      )
    ) {
      return;
    }
    const parsed = spanAttributesSchema.safeParse(event.payload);
    if (!parsed.success) return;
    for (const attribute of parsed.data.span.attributes ?? []) {
      if (!END_USER_KEYS.has(attribute.key)) continue;
      const value = stringValueSchema.safeParse(attribute.value);
      if (!value.success) continue;
      const userRef = value.data.stringValue;
      if (userRef === "" || Buffer.byteLength(userRef) > MAX_END_USER_BYTES) {
        continue;
      }
      const key = `${userRef}\0${event.traceId}`;
      if (!rows.has(key)) {
        rows.set(key, {
          ...ctx,
          userRef,
          traceId: event.traceId,
          firstSeq: firstSeq + i,
        });
      }
    }
  });
  return [...rows.values()];
}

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
 * added. Resources and scopes are reused only within the UTC day of `receivedAt` (day epoch): the
 * resource and scope events of a span are always in the same UTC day as the span. `onAppend` runs last, in the same transaction. Returns the number of events appended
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
      // Read after the lock is taken. The head row is locked `FOR UPDATE` until commit and every
      // append of the chain (the insert of its events and the bump of the head) runs under it,
      // so no other append adds events between `knownContent` and the insert, and `receivedAt`
      // follows the order of the chain (up to the clock differences of the app processes). That
      // is what makes the day epoch of the content sound.
      const receivedAt = new Date();
      const known = await knownContent(tx, ctx, receivedAt, [
        ...prepared.resources,
        ...prepared.scopes,
      ]);
      const events = [
        ...prepared.resources.filter((e) => !known.has(e.contentHash)),
        ...prepared.scopes.filter((e) => !known.has(e.contentHash)),
        ...prepared.spans,
      ];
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
      // Same transaction and under the head lock, so the month counter never drifts from the chain.
      if (prepared.spans.length > 0) {
        await countSpans(tx, ctx, receivedAt, prepared.spans.length);
      }
      // Spans are the last events of the batch, in batch order.
      const first = seq - prepared.spans.length + 1;
      // The trace lookup of the end users named in the spans (ADR-021), in the same transaction;
      // a trigger adds the trace to a pending erasure of the user. Before the hooks, which read it.
      const users = endUserRows(ctx, prepared.spans, first);
      for (let i = 0; i < users.length; i += INSERT_BATCH) {
        await tx
          .insert(endUserTrace)
          .values(users.slice(i, i + INSERT_BATCH))
          .onConflictDoNothing();
      }
      if (onAppend !== undefined) {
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
        isNull(evidenceEvent.redactedAt),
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

/**
 * Where `verifyChain` stands: the next seq, the hash of the last good row, the stored content
 * seen. `lenientUntil`: spans received before it may reference a resource or scope that the
 * retention cut deleted (those of the UTC day of the floor event, while a cut is half done).
 */
interface VerifyState {
  expectedSeq: number;
  prevHash: string | null;
  seen: { resource: Set<string>; scope: Set<string> };
  lenientUntil: Date | null;
}

/**
 * Checks a tombstone (end-user erasure): the payload is gone, so the row is not recomputed. Its
 * stored `hash` stays in the chain because the next row's `prev_hash` must equal it (checked on
 * that row).
 */
function verifyTombstone(
  row: EvidenceRow,
  state: VerifyState,
): ChainVerification | null {
  const stored = jsonValueSchema.safeParse(row.payload);
  if (
    row.kind !== "span" ||
    !stored.success ||
    canonicalJson(stored.data) !== canonicalJson(TOMBSTONE_PAYLOAD) ||
    row.traceId !== null ||
    row.spanId !== null ||
    row.eventTime !== null
  ) {
    return { ok: false, seq: row.seq, reason: "malformed tombstone" };
  }
  state.prevHash = row.hash;
  state.expectedSeq += 1;
  return null;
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
  if (row.redactedAt !== null) return verifyTombstone(row, state);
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
      (!state.seen.resource.has(refs.resource_hash) ||
        !state.seen.scope.has(refs.scope_hash)) &&
      (state.lenientUntil === null || row.receivedAt >= state.lenientUntil)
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
 * (so concurrent appends never show as a mismatch): gapless `seq` from 1 (from the floor when a
 * retention cut stored one: the `prev_hash` of the first remaining row must be the floor `hash`),
 * `prev_hash` links,
 * every `hash` over the envelope (so `kind` and `received_at` are bound), the columns derived
 * from the payload (`trace_id`, `span_id`, `event_time`, `content_hash`), that every span
 * references a resource and a scope stored earlier (and still stored), and the chain head.
 * Read-only.
 *
 * @public Integrity verifier of the ledger API (`GET /api/environments/:environmentId/chain/verify`).
 */
export function verifyChain(ctx: LedgerContext): Promise<ChainVerification> {
  return withTenant(
    ctx,
    async (tx): Promise<ChainVerification> => {
      const [floor] = await tx
        .select()
        .from(evidenceChainFloor)
        .where(floorFilter(ctx));
      const state: VerifyState = {
        expectedSeq: (floor?.seq ?? 0) + 1,
        prevHash: floor?.hash ?? null,
        seen: { resource: new Set(), scope: new Set() },
        lenientUntil:
          floor === undefined
            ? null
            : new Date(utcDayStart(floor.receivedAt).getTime() + 86_400_000),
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
      return {
        ok: true,
        length,
        headHash: state.prevHash,
        floor: floor?.seq ?? null,
      };
    },
    { projectId: ctx.projectId, snapshot: true },
  );
}

/**
 * Content hashes of the given resource and scope events that the chain received on the UTC day of
 * `receivedAt` (an event of an earlier day is not reused: day epoch, ADR-021). Must run under the
 * head lock of the chain (see `appendSpans`).
 */
async function knownContent(
  tx: TenantTx,
  ctx: LedgerContext,
  receivedAt: Date,
  events: readonly PreparedEvent[],
): Promise<Set<string>> {
  if (events.length === 0) return new Set();
  const dayStart = utcDayStart(receivedAt);
  const found = await Promise.all(
    (["resource", "scope"] as const).map((kind) =>
      latestStoredContent(
        tx,
        ctx,
        kind,
        events.map((e) => e.contentHash),
      ),
    ),
  );
  return new Set(
    found.flat().flatMap((r) => (r.receivedAt >= dayStart ? [r.hash] : [])),
  );
}

/** The newest stored copy of a resource or scope content. */
export interface StoredContent {
  hash: string;
  payload: unknown;
  receivedAt: Date;
}

/**
 * The newest stored copy of each given content hash of one kind: one backward probe of
 * `evidence_event_content_idx` per hash, so the cost does not grow with the number of UTC days a
 * content was stored on (ADR-021). Every copy of a hash has the same payload. A hash with no copy
 * is absent from the result.
 */
export async function latestStoredContent(
  tx: TenantTx,
  chain: LedgerContext,
  kind: "resource" | "scope",
  hashes: readonly string[],
): Promise<StoredContent[]> {
  const distinct = [...new Set(hashes)];
  if (distinct.length === 0) return [];
  const rows = await tx.execute<{
    hash: string;
    payload: unknown;
    received_at: Date | string;
  }>(sql`
    select c.hash, c.payload, c.received_at
    from unnest(${sql.param(distinct)}::text[]) as h(hash)
    cross join lateral (
      select e.content_hash as hash, e.payload, e.received_at
      from evidence_event e
      where e.tenant_id = ${chain.tenantId} and e.project_id = ${chain.projectId}
        and e.environment_id = ${chain.environmentId}
        and e.kind = ${kind} and e.kind <> 'span' and e.content_hash = h.hash
      order by e.seq desc limit 1) c`);
  return rows.map((r) => ({
    hash: r.hash,
    payload: r.payload,
    receivedAt: new Date(r.received_at),
  }));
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

function floorFilter(ctx: LedgerContext) {
  return and(
    eq(evidenceChainFloor.tenantId, ctx.tenantId),
    eq(evidenceChainFloor.projectId, ctx.projectId),
    eq(evidenceChainFloor.environmentId, ctx.environmentId),
  );
}

function chainFilterEvent(ctx: LedgerContext) {
  return and(
    eq(evidenceEvent.tenantId, ctx.tenantId),
    eq(evidenceEvent.projectId, ctx.projectId),
    eq(evidenceEvent.environmentId, ctx.environmentId),
  );
}
