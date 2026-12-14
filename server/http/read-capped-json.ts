import { createError } from "h3";
import { readLimitedBody } from "./read-limited-body";
import type { H3Event } from "h3";
import type { ZodType } from "zod";

/**
 * Reads a JSON body and validates it, refusing with 413 once it passes `maxBytes` (see
 * `readLimitedBody`: the rest of a larger body is never buffered). For unauthenticated routes, where
 * `readValidatedBody` would buffer any size. 400 when the body is empty, not JSON, or fails the schema.
 */
export async function readCappedJson<T>(
  event: H3Event,
  maxBytes: number,
  schema: ZodType<T>,
): Promise<T> {
  const body = await readLimitedBody(event, maxBytes);
  if (body === null) {
    throw createError({ statusCode: 413, statusMessage: "Payload too large" });
  }
  let json: unknown;
  try {
    json = JSON.parse(body.toString("utf8"));
  } catch {
    throw createError({ statusCode: 400, statusMessage: "Invalid JSON" });
  }
  const parsed = schema.safeParse(json);
  if (!parsed.success) {
    throw createError({ statusCode: 400, statusMessage: "Invalid body" });
  }
  return parsed.data;
}
