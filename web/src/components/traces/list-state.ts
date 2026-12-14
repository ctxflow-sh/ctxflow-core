/** Preserve the list URL while navigating to an opaque trace detail. */
export function rememberTraceList(base: string, query: Record<string, string>) {
  sessionStorage.setItem(`trace-list:${base}`, JSON.stringify(query));
}
