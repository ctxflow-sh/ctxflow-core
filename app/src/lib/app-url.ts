/** Absolute URL of an app path on the origin the SPA is open at (auth callbacks must not be relative). */
export function absoluteAppUrl(path: string): string {
  return new URL(path, location.origin).href;
}
