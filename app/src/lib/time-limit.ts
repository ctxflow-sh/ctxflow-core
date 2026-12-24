/** The time a write of an annotation, and a move of a queue, have to be answered. */
const LIMIT_MS = 15_000;

/** Said when the limit ran out: the server can have done it all the same. */
export const NO_REPLY =
  "No reply from the server: it may or may not have been done. Try again.";

/** One signal for every request of a write: once it ran out, no further request is sent. */
export const timeLimit = (): AbortSignal => AbortSignal.timeout(LIMIT_MS);

/** Whether a request ended because its limit ran out. */
export const isNoReply = (error: unknown): boolean =>
  error instanceof DOMException && error.name === "TimeoutError";

/** A read after a write: it is waited for no longer than the limit, and goes on by itself. */
export async function within(read: Promise<unknown>): Promise<void> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const limit = new Promise<void>((done) => {
    timer = setTimeout(done, LIMIT_MS);
  });
  try {
    await Promise.race([read, limit]);
  } finally {
    clearTimeout(timer);
  }
}
