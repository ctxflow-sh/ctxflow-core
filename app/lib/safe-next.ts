/** Same-origin path only, so a `?next` parameter cannot become an open redirect. */
export function safeNext(value: unknown): string {
  return typeof value === "string" && /^\/(?![/\\])/.test(value) ? value : "/";
}
