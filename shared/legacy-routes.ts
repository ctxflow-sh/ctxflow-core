/** Environment views renamed in the UX pass: old path segment to new one. The server redirects them (301). */
export const LEGACY_SEGMENTS: Readonly<Record<string, string>> = {
  actions: "tools",
  catalog: "documents",
  signals: "data-received",
};
