/**
 * Evidence ledger (M05 T9, ADR-007). The only module that writes or reads evidence rows, so a
 * mass store can replace Postgres behind `appendSpans` and `verifyChain` later. Appends are
 * serialized per chain (tenant, project, environment) by a row lock on the chain head.
 */
import { and, asc, eq, gt } from "drizzle-orm";
import { evidenceChainHead, evidenceEvent } from "../db/schema";
import { withTenant, type TenantTx } from "../utils/tenant";
import { chainHash, jsonValueSchema, type JsonValue } from "./canonical";

export { canonicalJson, chainHash, type JsonValue } from "./canonical";

/** Chain identity: where evidence is appended and read. */
export interface LedgerContext {
  tenantId: string;
  projectId: string;
  environmentId: string;
}

/** One span to append: indexed columns plus the canonical payload that is hashed. */
export interface LedgerSpan {
  traceId: string;
  spanId: string;
  /** Span start time, null when the producer sent none. */
  eventTime: Date | null;
  payload: JsonValue;
}

export type ChainVerification =
  | { ok: true; length: number; headHash: string | null }
  | { ok: false; seq: number; reason: string };

/** Rows per INSERT statement (12 columns each, far below the 65534 parameter limit). */
const INSERT_BATCH = 500;
/** Rows per read page of `verifyChain`. */
const READ_PAGE = 1000;

/**
 * Appends spans to the chain, in order, in one transaction. Returns the number appended and the
 * new head seq. A failed call appends nothing.
 */
export function appendSpans(
  ctx: LedgerContext,
  spans: readonly LedgerSpan[],
): Promise<{ appended: number; headSeq: number }> {
  return withTenant(
    ctx,
    async (tx) => {
      const head = await lockHead(tx, ctx);
      let seq = head.seq;
      let prevHash = head.hash;
      const rows: (typeof evidenceEvent.$inferInsert)[] = [];
      for (const span of spans) {
        seq += 1;
        const hash = chainHash(prevHash, span.payload);
        rows.push({
          tenantId: ctx.tenantId,
          projectId: ctx.projectId,
          environmentId: ctx.environmentId,
          seq,
          kind: "span",
          eventTime: span.eventTime,
          traceId: span.traceId,
          spanId: span.spanId,
          payload: span.payload,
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
      return { appended: rows.length, headSeq: seq };
    },
    { projectId: ctx.projectId },
  );
}

/**
 * Recomputes the whole chain and compares it with what is stored: gapless `seq` from 1,
 * `prev_hash` links, each `hash`, and the chain head. Read-only.
 */
export function verifyChain(ctx: LedgerContext): Promise<ChainVerification> {
  return withTenant(
    ctx,
    async (tx): Promise<ChainVerification> => {
      let expectedSeq = 1;
      let prevHash: string | null = null;
      for (;;) {
        const page = await tx
          .select()
          .from(evidenceEvent)
          .where(
            and(chainFilterEvent(ctx), gt(evidenceEvent.seq, expectedSeq - 1)),
          )
          .orderBy(asc(evidenceEvent.seq))
          .limit(READ_PAGE);
        if (page.length === 0) break;
        for (const row of page) {
          if (row.seq !== expectedSeq) {
            return { ok: false, seq: expectedSeq, reason: "gap in seq" };
          }
          if (row.prevHash !== prevHash) {
            return { ok: false, seq: row.seq, reason: "prev_hash mismatch" };
          }
          const payload = jsonValueSchema.safeParse(row.payload);
          if (!payload.success) {
            return { ok: false, seq: row.seq, reason: "payload is not JSON" };
          }
          if (chainHash(prevHash, payload.data) !== row.hash) {
            return { ok: false, seq: row.seq, reason: "hash mismatch" };
          }
          prevHash = row.hash;
          expectedSeq += 1;
        }
      }
      const [head] = await tx
        .select()
        .from(evidenceChainHead)
        .where(chainFilter(ctx));
      const length = expectedSeq - 1;
      if ((head?.seq ?? 0) !== length || (head?.hash ?? null) !== prevHash) {
        return { ok: false, seq: length, reason: "chain head mismatch" };
      }
      return { ok: true, length, headHash: prevHash };
    },
    { projectId: ctx.projectId },
  );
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
