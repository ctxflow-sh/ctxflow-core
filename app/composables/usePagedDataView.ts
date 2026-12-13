/**
 * Fetches one page of a cursor-paginated data view of the environment (`/api/environments/:id/data/<segment>`)
 * for the current range, with the pager: a new range starts again from the first page and the
 * fetch runs again when the environment gets its data. The read belongs to `reads` (the loading
 * state of the page).
 */
export function usePagedDataView<T extends { nextCursor: string | null }>(
  reads: ViewReads,
  env: EnvironmentView,
  segment: string,
) {
  const pager = useKeysetPager();
  const { data, error, status, refresh } = useWindowRead<T>(reads, {
    url: `/api/environments/${encodeURIComponent(env.environmentId)}/data/${segment}`,
    query: computed(() => ({
      ...env.range.value,
      cursor: pager.cursor.value,
    })),
  });
  watch(env.rangeKey, () => {
    if (!env.restoring.value) pager.reset();
  });
  reads.restorePoint(pager.snapshot, pager.restore);
  env.refreshWhenReady(refresh);
  /** Moves to the next page, when the current one says there is one. */
  function older(): void {
    const next = data.value?.nextCursor;
    if (next) pager.older(next);
  }
  return { data, error, status, refresh, pager, older };
}
