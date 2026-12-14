import { getRequestHeader, readRawBody } from "h3";
import type { H3Event } from "h3";
import { isWorkers } from "../utils/request-scope";

/**
 * Reads the request body, or returns null when it exceeds `maxBytes`: by its `content-length`
 * before reading anything, and while reading when the length is missing or the body is chunked.
 * On Node it iterates the request stream and stops at the limit, leaving it paused, so the rest of
 * the body is never buffered; the response then carries `connection: close`. On Workers Nitro has already buffered the body and its mock
 * request is not async-iterable, so it reads the raw body.
 */
export async function readLimitedBody(
  event: H3Event,
  maxBytes: number,
): Promise<Buffer | null> {
  const declared = Number(getRequestHeader(event, "content-length") ?? 0);
  if (declared > maxBytes) return null;
  if (isWorkers()) {
    const body = await readRawBody(event, false);
    if (body === undefined) return Buffer.alloc(0);
    return body.length > maxBytes ? null : body;
  }
  const chunks: Uint8Array[] = [];
  let size = 0;
  const { req, res } = event.node;
  // Not `for await` with an early exit: leaving that loop destroys the request and its socket, and
  // the client would see a reset instead of the 413.
  const parts = req[Symbol.asyncIterator]();
  for (;;) {
    const next = await parts.next();
    if (next.done === true) break;
    const chunk: string | Uint8Array = next.value;
    const part = typeof chunk === "string" ? Buffer.from(chunk) : chunk;
    size += part.length;
    if (size > maxBytes) {
      // The stream stays paused, so nothing more is buffered. After the response Node drops the rest
      // of the body, and `connection: close` makes it close the socket.
      res.setHeader("connection", "close");
      return null;
    }
    chunks.push(part);
  }
  return Buffer.concat(chunks);
}
