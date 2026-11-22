/** Validation of the dates a view reads from the URL, so a hand-edited query never reaches `toISOString()` or the API. */
import { z } from "zod";

const isoDateTime = z.iso.datetime({ offset: true });

/** The ISO 8601 datetime `value` when it is valid (the API's `from` / `to` format), else undefined. */
export function isoBound(value: string | undefined): string | undefined {
  return value !== undefined && isoDateTime.safeParse(value).success
    ? value
    : undefined;
}

/** True for a real calendar day written `YYYY-MM-DD` (the date inputs). */
export function isDay(value: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) return false;
  const at = new Date(`${value}T00:00:00Z`);
  return !Number.isNaN(at.getTime()) && at.toISOString().slice(0, 10) === value;
}
