/**
 * Trace read use cases: a bounded read of one environment (`readTraceOf`) and a page of spans or
 * traces (`readTracePageOf`). The rules are in `trace.rules.ts`, the SQL in `trace.repo.ts`.
 */
import type {
  SpansQuery,
  TraceIndexing,
  TracesQuery,
} from "#shared/trace-read";
import type { LedgerContext } from "../ledger";
import type { TenantContext } from "../utils/tenant-context";
import { nestedTransaction, withEnvironment, type Tx } from "../utils/tenant";
import * as traceRepo from "./trace.repo";
import {
  anchorOf,
  planTraceQuery,
  textCursorOf,
  type Prepared,
} from "./trace.rules";

/** `prepare` of a trace read: parses the query and finds its anchor, inside the read transaction. */
type TracePrepare<P> = (tx: Tx, chain: LedgerContext) => P | Promise<P>;

/** `read` of a trace read: runs in an inner transaction with the projection state and what `prepare` returned. */
type TraceReader<P, T> = (
  tx: Tx,
  chain: LedgerContext,
  indexing: TraceIndexing,
  prepared: P,
) => Promise<T>;

/**
 * Whether the span projection of a chain has reached its ledger head. Read only: a chain behind
 * its head stays `building` until `pnpm span:rebuild` projects it.
 */
async function traceIndexing(
  tx: Tx,
  chain: LedgerContext,
): Promise<TraceIndexing> {
  const { lastSeq, headSeq } = await traceRepo.projectionState(tx, chain);
  return { state: lastSeq >= headSeq ? "ready" : "building" };
}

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
    async (tx, chain) => {
      await traceRepo.limitStatementTime(tx);
      const prepared = await prepare(tx, chain);
      const indexing = await traceIndexing(tx, chain);
      try {
        const value = await nestedTransaction(tx, (inner) =>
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

/** Validates and resolves the cursor of a query before the read (the anchor of a text sort is read from the database). */
async function prepareTraceQuery(
  tx: Tx,
  chain: LedgerContext,
  query: SpansQuery | TracesQuery,
  type: "span" | "trace",
): Promise<Prepared> {
  const plan = planTraceQuery(chain, query, type, new Date());
  const text = textCursorOf(plan);
  const textValue =
    text === undefined
      ? undefined
      : await traceRepo.textAnchorRows(
          tx,
          chain,
          query,
          type,
          plan.window,
          text,
        );
  return {
    window: plan.window,
    limit: plan.limit,
    filterDigest: plan.filterDigest,
    ...anchorOf(plan, textValue),
  };
}

/**
 * `readTraceOf` for a page of `type` (spans or traces): prepare the query, `list` it, and add the
 * projection state to the page.
 */
export function readTracePageOf<
  Q extends SpansQuery | TracesQuery,
  T extends object,
>(
  ctx: TenantContext,
  environmentId: string,
  query: Q,
  type: "span" | "trace",
  list: (
    tx: Tx,
    chain: LedgerContext,
    query: Q,
    prepared: Prepared,
  ) => Promise<T>,
): Promise<T & { indexing: TraceIndexing }> {
  return readTraceOf(
    ctx,
    environmentId,
    (tx, chain) => prepareTraceQuery(tx, chain, query, type),
    async (tx, chain, indexing, prepared) => ({
      ...(await list(tx, chain, query, prepared)),
      indexing,
    }),
  );
}
