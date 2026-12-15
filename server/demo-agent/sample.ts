/** Loads the sample spans of the demo project (stub: the real loader replaces this file). */
export function loadSampleData(
  _chain: { tenantId: string; projectId: string; environmentId: string },
  _now: Date,
): Promise<{ spans: number }> {
  return Promise.resolve({ spans: 0 });
}
