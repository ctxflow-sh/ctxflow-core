/**
 * Shapes that are the same in every endpoint of the wire: ISO 8601 times, ids and cursor pages.
 * A shared module imports them from here and never redefines them.
 */
import { z } from "zod";

/** An ISO 8601 date-time string (UTC, `Z`); the one format of every time on the wire. */
export const isoDateTime = z.iso.datetime();

/** An ISO 8601 date-time string that may carry an offset (`+02:00`), for times a client sends. */
export const isoDateTimeOffset = z.iso.datetime({ offset: true });

/** Id of a row of ours (organization, project, environment, key): an opaque non-empty string. */
export const idSchema = z.string().min(1);

/** Output of a paged list; `nextCursor` is null on the last page. */
export function pageOutput<T extends z.ZodType>(item: T) {
  return z.object({
    items: z.array(item),
    nextCursor: z.string().min(1).nullable(),
  });
}
