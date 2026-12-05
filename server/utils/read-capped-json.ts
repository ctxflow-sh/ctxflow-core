import type { H3Event } from "h3";
import type { ZodType } from "zod";

/**
 * Reads a JSON body and validates it, refusing with 413 once it passes `maxBytes`: by its
 * `content-length` before reading anything, and while reading when the length is missing or the
 * body is chunked. For unauthenticated routes, where `readValidatedBody` would buffer any size.
 * 400 when the body is empty, not JSON, or fails the schema.
 */
export async function readCappedJson<T>(
  event: H3Event,
  maxBytes: number,
  schema: ZodType<T>,
): Promise<T> {
  const tooLarge = () =>
    createError({ statusCode: 413, statusMessage: "Payload too large" });
  const declared = Number(getRequestHeader(event, "content-length") ?? 0);
  if (declared > maxBytes) throw tooLarge();
  const decoder = new TextDecoder();
  let text = "";
  let total = 0;
  const reader = getRequestWebStream(event)?.getReader();
  while (reader !== undefined) {
    const { done, value } = await reader.read();
    if (done) break;
    total += value.byteLength;
    if (total > maxBytes) {
      throw tooLarge();
    }
    text += decoder.decode(value, { stream: true });
  }
  let json: unknown;
  try {
    json = JSON.parse(text + decoder.decode());
  } catch {
    throw createError({ statusCode: 400, statusMessage: "Invalid JSON" });
  }
  const parsed = schema.safeParse(json);
  if (!parsed.success) {
    throw createError({ statusCode: 400, statusMessage: "Invalid body" });
  }
  return parsed.data;
}
