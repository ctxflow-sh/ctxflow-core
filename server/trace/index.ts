import { sql } from "drizzle-orm";
import type { z } from "zod";
import type { H3Event } from "h3";
import type { LedgerContext } from "../ledger";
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

/** Authorize and execute a bounded environment-scoped trace read. */
export async function readTrace<P, T>(
  event: H3Event,
  prepare: (tx: TenantTx, chain: LedgerContext) => P | Promise<P>,
  read: (
    tx: TenantTx,
    chain: LedgerContext,
    indexing: TraceIndexing,
    prepared: P,
  ) => Promise<T>,
): Promise<T> {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const environmentId = getRouterParam(event, "environmentId");
  if (!environmentId)
    throw createError({
      statusCode: 400,
      statusMessage: "Invalid environment",
    });
  try {
    const result = await withEnvironment(
      ctx,
      environmentId,
      async (tx, chain) => {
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
  } catch (error) {
    let cause: unknown = error;
    while (typeof cause === "object" && cause !== null) {
      if ("code" in cause && cause.code === "57014")
        throw createError({
          statusCode: 503,
          statusMessage: "Trace query timed out; narrow the filters",
        });
      cause = "cause" in cause ? cause.cause : undefined;
    }
    throw error;
  }
}
/** Validate a trace query and return a safe client error on failure. */
export function parseTraceQuery<T>(schema: z.ZodType<T>, value: unknown): T {
  const result = schema.safeParse(value);
  if (!result.success)
    throw createError({
      statusCode: 400,
      statusMessage: "Invalid trace query",
    });
  return result.data;
}
