/**
 * The pages read after the first one of a list paged by offset ("show more": none is out of reach).
 * A new first page (range, refresh) starts again, and an answer asked for the one before it is dropped.
 */
import { computed, ref, shallowRef, watch, type Ref } from "vue";
import { useAfterDelay } from "@/composables/useAfterDelay";

interface OffsetPage<I> {
  items: I[];
  nextOffset: number | null;
}

/** The first page `first` with the pages `read` after it, and the state of that read. */
export function useOffsetMore<I, P extends OffsetPage<I>>(
  first: Readonly<Ref<P | null | undefined>>,
  /** Reads the page that starts at `offset`, over what `page` was read for. */
  read: (page: P, offset: number) => Promise<OffsetPage<I>>,
) {
  const further = shallowRef<I[]>([]);
  const nextOffset = ref<number | null>(null);
  const loading = ref(false);
  const failed = ref(false);
  const loadingLate = useAfterDelay(loading);
  /** Number of the first page on screen: an answer asked for another one is dropped. */
  let asked = 0;
  watch(
    first,
    (page) => {
      asked++;
      further.value = [];
      nextOffset.value = page?.nextOffset ?? null;
      loading.value = false;
      failed.value = false;
    },
    // Before any other watcher of the page asks for more.
    { immediate: true, flush: "sync" },
  );
  /** The first page with the items read since. */
  const shown = computed(() =>
    first.value === null || first.value === undefined
      ? null
      : { ...first.value, items: [...first.value.items, ...further.value] },
  );

  async function loadMore(): Promise<void> {
    const page = first.value;
    const offset = nextOffset.value;
    if (!page || offset === null || loading.value) return;
    const turn = asked;
    loading.value = true;
    failed.value = false;
    try {
      const next = await read(page, offset);
      if (turn !== asked) return;
      further.value = [...further.value, ...next.items];
      nextOffset.value = next.nextOffset;
    } catch {
      if (turn === asked) failed.value = true;
    } finally {
      if (turn === asked) loading.value = false;
    }
  }

  return { shown, nextOffset, loading, loadingLate, failed, loadMore };
}
