/** The options of an infinite query over an API that pages by `nextCursor`. `read` reads the page of a cursor. */
export function cursorPages<Page extends { nextCursor: string | null }>(
  read: (at: { cursor?: string }, signal: AbortSignal) => Promise<Page>,
) {
  return {
    queryFn: ({
      pageParam,
      signal,
    }: {
      pageParam: string | undefined;
      signal: AbortSignal;
    }) => read(pageParam === undefined ? {} : { cursor: pageParam }, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last: Page) => last.nextCursor ?? undefined,
  };
}
