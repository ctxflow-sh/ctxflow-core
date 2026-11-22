/**
 * Keyset cursor of one list held in the URL query (`name`), so Back / Forward and reloads keep the
 * page. Older pushes a history entry, so Newer is the browser's Back when it was walked here; after
 * a reload or a deep link it goes to the newest page.
 */
export function useUrlCursor(name: string) {
  const route = useRoute();
  const router = useRouter();
  const cursor = computed(() => {
    const v = route.query[name];
    const first = Array.isArray(v) ? v[0] : v;
    return typeof first === "string" && first !== "" ? first : undefined;
  });
  /** Pages walked with Older since this page was opened. */
  const walked = ref(0);

  /** The current query with this cursor set to `next` (removed when undefined). */
  function queryWith(next?: string) {
    const rest = Object.fromEntries(
      Object.entries(route.query).filter(([key]) => key !== name),
    );
    return next === undefined ? rest : { ...rest, [name]: next };
  }
  async function older(next: string): Promise<void> {
    walked.value++;
    await router.push({ query: queryWith(next) });
  }
  async function newer(): Promise<void> {
    if (walked.value > 0) {
      walked.value--;
      router.back();
    } else {
      await router.push({ query: queryWith() });
    }
  }
  return {
    cursor,
    hasNewer: computed(() => cursor.value !== undefined),
    older,
    newer,
    queryWith,
    /** Forgets the walk (the filters changed: the list starts again). */
    reset: () => {
      walked.value = 0;
    },
  };
}
