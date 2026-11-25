import { and, eq } from "drizzle-orm";
import type { OmissionCounts, TurnSummary } from "#shared/agent-read";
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

/** Cursor of a count-sorted page: count, short tie-break key (a hash) and a best-effort bound (not a snapshot). */
export function encodeCountCursor(
  count: number,
  key: string,
  asOf: number,
): string {
  return Buffer.from(JSON.stringify([count, key, asOf])).toString("base64url");
}

/** Parts of a cursor that is a base64url JSON array (`encodeCountCursor` and the like); empty on anything else. */
export function decodeJsonCursor(cursor: string): unknown[] {
  let parsed: unknown;
  try {
    parsed = JSON.parse(Buffer.from(cursor, "base64url").toString());
  } catch {
    parsed = null;
  }
  return Array.isArray(parsed) ? parsed : [];
}

/** Decodes `encodeCountCursor`; throws 400 on anything else. */
export function decodeCountCursor(cursor: string): {
  count: number;
  key: string;
  asOf: number;
} {
  const [count, key, asOf] = decodeJsonCursor(cursor);
  if (
    typeof count !== "number" ||
    !Number.isSafeInteger(count) ||
    typeof key !== "string" ||
    typeof asOf !== "number" ||
    !Number.isSafeInteger(asOf)
  ) {
    throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
  }
  return { count, key, asOf };
}

/** The time of a cursor as Postgres prints a timestamptz (`2026-11-18 18:24:05.729+00`). */
const CURSOR_TIME =
  /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}(\.\d{1,6})?[+-](0\d|1[0-5])(:[0-5]\d)?$/;

/** True for a time in the format we emit that is also a real instant (no 02-30, no hour 25). */
export function validCursorTime(time: string): boolean {
  if (!CURSOR_TIME.test(time)) return false;
  // The wall-clock part read as UTC: it only has to be a real date and time, whatever the offset.
  const wall = new Date(`${time.slice(0, 19).replace(" ", "T")}Z`);
  return (
    !Number.isNaN(wall.getTime()) &&
    wall.toISOString().slice(0, 19) === time.slice(0, 19).replace(" ", "T")
  );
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
export function toTurnSummary(
  row: typeof turn.$inferSelect,
  omissionsByKind: OmissionCounts,
): TurnSummary {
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
    omissionsByKind,
  };
}
