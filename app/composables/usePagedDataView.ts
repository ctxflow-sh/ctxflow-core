/**
 * Fetches one page of a cursor-paginated data view of the environment (`/api/environments/:id/data/<segment>`)
 * for the current range, with the pager: a new range starts again from the first page and the
 * fetch runs again when the environment gets its data.
 */
export async function usePagedDataView<T extends { nextCursor: string | null }>(
  env: Awaited<ReturnType<typeof useEnvironmentView>>,
  segment: string,
) {
  const pager = useKeysetPager();
  const { data, error, refresh } = await useFetch<T>(
    `/api/environments/${encodeURIComponent(env.environmentId)}/data/${segment}`,
    {
      query: computed(() => ({
        ...env.range.value,
        cursor: pager.cursor.value,
      })),
    },
  );
  watch(env.rangeKey, () => pager.reset());
  env.refreshWhenReady(refresh);
  /** Moves to the next page, when the current one says there is one. */
  function older(): void {
    const next = data.value?.nextCursor;
    if (next) pager.older(next);
  }
  return { data, error, refresh, pager, older };
}
