import { and, eq } from "drizzle-orm";
import type { TurnSummary } from "#shared/agent-read";
import { environment, type turn } from "../db/schema";
import type { TenantContext } from "./require-permission";

/** Encodes the keyset position (time, id) of the last row of a page. */
export function encodeCursor(time: Date | null, id: number): string {
  return Buffer.from(`${time?.toISOString() ?? ""}|${id}`).toString(
    "base64url",
  );
}

/**
 * Decodes `encodeCursor`; throws 400 on anything else. `timeRequired` is true when the sorted
 * column is NOT NULL, so a cursor without a time is invalid.
 */
export function decodeCursor(
  cursor: string,
  timeRequired: boolean,
): { time: Date | null; id: number } {
  const [time = "", rawId = ""] = Buffer.from(cursor, "base64url")
    .toString()
    .split("|");
  const id = rawId === "" ? Number.NaN : Number(rawId);
  const date = time === "" ? null : new Date(time);
  if (
    !Number.isSafeInteger(id) ||
    id <= 0 ||
    (date === null && timeRequired) ||
    (date !== null && Number.isNaN(date.getTime()))
  ) {
    throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
  }
  return { time: date, id };
}

/** The project of an environment of the caller's tenant; throws 404 for any other environment. */
export async function requireEnvironmentProject(
  ctx: TenantContext,
  environmentId: string,
): Promise<string> {
  const [env] = await withTenant(ctx, (tx) =>
    tx
      .select({ projectId: environment.projectId })
      .from(environment)
      .where(
        and(
          eq(environment.tenantId, ctx.tenantId),
          eq(environment.id, environmentId),
        ),
      ),
  );
  if (!env) {
    throw createError({
      statusCode: 404,
      statusMessage: "Environment not found",
    });
  }
  return env.projectId;
}

/** Wire form of a `turn` row. */
export function toTurnSummary(row: typeof turn.$inferSelect): TurnSummary {
  return {
    id: row.id,
    conversationId: row.conversationId,
    seq: row.seq,
    traceId: row.traceId,
    startedAt: row.startedAt?.toISOString() ?? null,
    endedAt: row.endedAt?.toISOString() ?? null,
    tokensIn: row.tokensIn,
    tokensOut: row.tokensOut,
    model: row.model,
    status: row.status,
  };
}
