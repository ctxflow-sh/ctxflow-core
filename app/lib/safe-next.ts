/** Dummy base to resolve `?next` against; nothing is requested from it. */
const BASE = "https://x";

/** Same-origin path only, so a `?next` parameter cannot become an open redirect. */
export function safeNext(value: unknown): string {
  if (typeof value !== "string" || !value.startsWith("/")) return "/";
  // eslint-disable-next-line no-control-regex -- rejects control characters on purpose
  if (value.startsWith("//") || /[\\\u0000-\u001f\u007f]/.test(value))
    return "/";
  try {
    return new URL(value, BASE).origin === BASE ? value : "/";
  } catch {
    return "/";
  }
}
