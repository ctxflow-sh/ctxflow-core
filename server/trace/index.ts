import { sql } from "drizzle-orm";
import type { z } from "zod";
import type { H3Event } from "h3";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { catchUp } from "./backfill";

/** Authorize and execute a bounded environment-scoped trace read. */
export async function readTrace<T>(
  event: H3Event,
  read: (
    tx: TenantTx,
    chain: LedgerContext,
    indexing: Awaited<ReturnType<typeof catchUp>>,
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
    return await withEnvironment(ctx, environmentId, async (tx, chain) => {
      await tx.execute(sql`set local statement_timeout = '3s'`);
      const indexing = await catchUp(tx, chain);
      return read(tx, chain, indexing);
    });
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
