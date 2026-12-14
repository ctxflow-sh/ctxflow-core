import { createError } from "h3";
import { type SQL, sql } from "drizzle-orm";

/**
 * Decodes the legacy `ISO time|id` cursor (millisecond time) that older clients may still send; throws 400 on
 * anything else. `timeRequired` is true when the sorted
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

/** Row comparison `(a, b) < (x, y)` (`>` for `asc`): the rows after a keyset position when all columns sort alike. */
export function keysetAfter(
  columns: SQL[],
  values: SQL[],
  direction: "asc" | "desc",
): SQL {
  if (columns.length === 0 || columns.length !== values.length) {
    throw new Error(
      "keysetAfter: columns and values must be the same non-empty length",
    );
  }
  const op = direction === "asc" ? sql`>` : sql`<`;
  const comma = sql`, `;
  return sql`(${sql.join(columns, comma)}) ${op} (${sql.join(values, comma)})`;
}

/** Cursor of a time-sorted page: the Postgres text of a timestamptz (`col::text`, microseconds) and a tie-break key. */
export function encodeTimeCursor(time: string, key: string | number): string {
  return Buffer.from(JSON.stringify([time, key])).toString("base64url");
}

/**
 * Decodes `encodeTimeCursor`; throws 400 on anything else. The time is checked with `validCursorTime`, so it
 * is safe to cast in SQL. The key is returned as it was encoded for the caller to check.
 */
export function decodeTimeCursor(cursor: string): {
  time: string;
  key: unknown;
} {
  const [time, key] = decodeJsonCursor(cursor);
  if (typeof time !== "string" || !validCursorTime(time)) {
    throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
  }
  return { time, key };
}
