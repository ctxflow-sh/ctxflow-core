import { withEnvironment, dbOf } from "../utils/tenant";
import { sql } from "drizzle-orm";
import type { LedgerContext } from "../ledger";
import type { TenantContext } from "../utils/require-permission";
import type { TenantTx } from "../utils/tenant";
import type { TraceIndexing } from "#shared/trace-read";
import { rebuildState } from "./rebuild";

/**
 * Whether the span projection of a chain has reached its ledger head. Read only: a chain behind
 * its head stays `building` until `pnpm span:rebuild` projects it.
 */
async function traceIndexing(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<TraceIndexing> {
  const { lastSeq, headSeq } = await rebuildState(tx, chain);
  return { state: lastSeq >= headSeq ? "ready" : "building" };
}

/** True when `error` (or a cause of it) is Postgres cancelling a statement past `statement_timeout` (57014). */
export function isStatementTimeout(error: unknown): boolean {
  let cause: unknown = error;
  while (typeof cause === "object" && cause !== null) {
    if ("code" in cause && cause.code === "57014") return true;
    cause = "cause" in cause ? cause.cause : undefined;
  }
  return false;
}

/** `prepare` of a trace read: parses the query and finds its anchor, inside the read transaction. */
type TracePrepare<P> = (tx: TenantTx, chain: LedgerContext) => P | Promise<P>;

/** `read` of a trace read: runs in an inner transaction with the projection state and what `prepare` returned. */
type TraceReader<P, T> = (
  tx: TenantTx,
  chain: LedgerContext,
  indexing: TraceIndexing,
  prepared: P,
) => Promise<T>;

/**
 * Executes a bounded trace read of one environment of the caller's tenant: a 3 s statement
 * timeout, `prepare` (parse the query, find the anchor), the projection state and `read` in an inner
 * transaction. A statement that times out surfaces as the Postgres error (`isStatementTimeout`).
 */
export async function readTraceOf<P, T>(
  ctx: TenantContext,
  environmentId: string,
  prepare: TracePrepare<P>,
  read: TraceReader<P, T>,
): Promise<T> {
  const result = await withEnvironment(
    ctx,
    environmentId,
    async (uow, chain) => {
      const tx = dbOf(uow);
      await tx.execute(sql`set local statement_timeout = '3s'`);
      const prepared = await prepare(tx, chain);
      const indexing = await traceIndexing(tx, chain);
      try {
        const value = await tx.transaction((inner) =>
          read(inner, chain, indexing, prepared),
        );
        return { ok: true as const, value };
      } catch (error) {
        return { ok: false as const, error };
      }
    },
  );
  if (!result.ok) throw result.error;
  return result.value;
}
