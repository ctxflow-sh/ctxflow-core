/**
 * Evidence ledger I/O: the only code that writes or reads evidence rows, so a mass store can
 * replace Postgres behind it later. Appends are serialized per chain (tenant, project,
 * environment) by a row lock on the chain head.
 *
 * Retention deletes a prefix of a chain (`server/retention/retention.service.ts`) and stores the
 * floor (`evidence_chain_floor`); verification starts there. Resources and scopes are stored once
 * per UTC day (see `knownContent`), so a prefix cut at a day boundary keeps every remaining span
 * next to its resource and scope.
 */
import { and, asc, eq, gt, sql } from "drizzle-orm";
import {
  endUserTrace,
  evidenceChainFloor,
  evidenceChainHead,
  evidenceEvent,
} from "../db/schema";
import { countSpans } from "../limits/limits.repo";
import { dbOf, type TenantTx, type Tx } from "../utils/tenant";
import {
  INSERT_BATCH,
  READ_PAGE,
  utcDayStart,
  type EndUserTraceRow,
  type LedgerContext,
  type NewEvidenceEvent,
  type PreparedEvent,
} from "./ledger.rules";

/** A stored ledger row. */
export type EvidenceRow = typeof evidenceEvent.$inferSelect;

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

/** Creates the chain head when missing, then locks it until the transaction ends. */
export async function lockHead(
  uow: Tx,
  ctx: LedgerContext,
): Promise<{ seq: number; hash: string | null }> {
  const tx = dbOf(uow);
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

/**
 * Content hashes of the given resource and scope events that the chain received on the UTC day of
 * `receivedAt` (an event of an earlier day is not reused: day epoch). Must run under the
 * head lock of the chain (see `appendSpans`).
 */
export async function knownContent(
  uow: Tx,
  ctx: LedgerContext,
  receivedAt: Date,
  events: readonly PreparedEvent[],
): Promise<Set<string>> {
  if (events.length === 0) return new Set();
  const dayStart = utcDayStart(receivedAt);
  const found = await Promise.all(
    (["resource", "scope"] as const).map((kind) =>
      latestStoredContent(
        dbOf(uow),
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

/** Inserts the chain rows of an append, in batches. */
export async function insertEvents(
  uow: Tx,
  rows: readonly NewEvidenceEvent[],
): Promise<void> {
  const tx = dbOf(uow);
  for (let i = 0; i < rows.length; i += INSERT_BATCH) {
    await tx.insert(evidenceEvent).values(rows.slice(i, i + INSERT_BATCH));
  }
}

/** Moves the chain head to (`seq`, `hash`). */
export async function updateHead(
  uow: Tx,
  ctx: LedgerContext,
  seq: number,
  hash: string | null,
): Promise<void> {
  await dbOf(uow)
    .update(evidenceChainHead)
    .set({ seq, hash })
    .where(chainFilter(ctx));
}

/** Adds `count` spans received at `receivedAt` to the month counter of the tenant. */
export function countSpansIn(
  uow: Tx,
  ctx: LedgerContext,
  receivedAt: Date,
  count: number,
): Promise<void> {
  return countSpans(dbOf(uow), ctx, receivedAt, count);
}

/** Inserts the end-user trace lookup rows, in batches; a row that exists is left as it is. */
export async function insertEndUserTraces(
  uow: Tx,
  users: readonly EndUserTraceRow[],
): Promise<void> {
  const tx = dbOf(uow);
  for (let i = 0; i < users.length; i += INSERT_BATCH) {
    await tx
      .insert(endUserTrace)
      .values(users.slice(i, i + INSERT_BATCH))
      .onConflictDoNothing();
  }
}

/** Runs an append hook on the transaction of the append. */
export function runHook(
  uow: Tx,
  hook: AppendHook,
  spanSeqs: readonly number[],
  info: AppendInfo,
): Promise<void> {
  return hook(dbOf(uow), spanSeqs, info);
}

/** The floor a retention cut stored for the chain, or undefined. */
export async function readFloor(
  uow: Tx,
  ctx: LedgerContext,
): Promise<{ seq: number; hash: string; receivedAt: Date } | undefined> {
  const [floor] = await dbOf(uow)
    .select()
    .from(evidenceChainFloor)
    .where(floorFilter(ctx));
  return floor;
}

/** The next page of ledger rows after `afterSeq`, by `seq`. */
export function readPage(
  uow: Tx,
  ctx: LedgerContext,
  afterSeq: number,
): Promise<EvidenceRow[]> {
  return dbOf(uow)
    .select()
    .from(evidenceEvent)
    .where(and(chainFilterEvent(ctx), gt(evidenceEvent.seq, afterSeq)))
    .orderBy(asc(evidenceEvent.seq))
    .limit(READ_PAGE);
}

/** The stored head of the chain, or undefined when it has none. */
export async function readHead(
  uow: Tx,
  ctx: LedgerContext,
): Promise<{ seq: number; hash: string | null } | undefined> {
  const [head] = await dbOf(uow)
    .select()
    .from(evidenceChainHead)
    .where(chainFilter(ctx));
  return head;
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
 * content was stored on. Every copy of a hash has the same payload. A hash with no copy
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
