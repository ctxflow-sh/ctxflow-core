/** Reads and writes small JSON cookies (the SPA keeps the last environment and the range in them). */

/** Value of the cookie `name`, JSON-decoded, or null when it is absent or not JSON. */
export function readCookie(name: string): unknown {
  const prefix = `${encodeURIComponent(name)}=`;
  const entry = document.cookie
    .split("; ")
    .find((part) => part.startsWith(prefix));
  if (entry === undefined) return null;
  try {
    return JSON.parse(decodeURIComponent(entry.slice(prefix.length)));
  } catch {
    return null;
  }
}

/** Writes `value` (JSON) as the cookie `name`, same site `lax`, for `maxAgeSeconds`; null removes it. */
export function writeCookie(
  name: string,
  value: unknown,
  maxAgeSeconds: number,
): void {
  const encoded =
    value === null ? "" : encodeURIComponent(JSON.stringify(value));
  const age = value === null ? 0 : maxAgeSeconds;
  document.cookie = `${encodeURIComponent(name)}=${encoded}; path=/; max-age=${age}; samesite=lax`;
}
