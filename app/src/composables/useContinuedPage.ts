import {
  computed,
  onScopeDispose,
  ref,
  shallowRef,
  toValue,
  watch,
  type MaybeRefOrGetter,
  type ShallowRef,
} from "vue";
import { isAbort } from "@/lib/errors";

/**
 * A filtered keyset page may come back empty with a cursor: the server stopped looking before it found an
 * item. This reads on until a page has items or there is no cursor left, so a list never says "no results"
 * while there is more to search. `stop` ends the search and `resume` goes on from where it was.
 */
export function useContinuedPage<
  T extends { items: readonly unknown[]; nextCursor: string | null },
>(
  base: MaybeRefOrGetter<T | null | undefined>,
  options: {
    /** What the list asks for (without the cursor): a change ends the search. */
    key: MaybeRefOrGetter<string>;
    read: (cursor: string, signal: AbortSignal) => Promise<T>;
  },
) {
  /** The last page read after `base`; null until then. */
  const later: ShallowRef<T | null> = shallowRef(null);
  const searching = ref(false);
  const error = ref<unknown>(null);
  let controller: AbortController | null = null;

  const page = computed(() => later.value ?? toValue(base));
  /** There is more to search and nothing to show yet. */
  const pending = computed(() => {
    const p = page.value;
    return !!p && p.items.length === 0 && p.nextCursor !== null;
  });

  function stop(): void {
    controller?.abort();
    controller = null;
    searching.value = false;
  }
  async function resume(): Promise<void> {
    stop();
    error.value = null;
    const current = new AbortController();
    controller = current;
    searching.value = true;
    try {
      while (!current.signal.aborted && pending.value) {
        const cursor = page.value?.nextCursor;
        if (typeof cursor !== "string") break;
        const next = await options.read(cursor, current.signal);
        if (controller !== current) return;
        later.value = next;
      }
    } catch (e) {
      if (controller === current && !isAbort(e)) error.value = e;
    }
    if (controller === current) searching.value = false;
  }

  watch(
    [() => toValue(base), () => toValue(options.key)],
    ([now], [before]) => {
      // The key moves before its page arrives: the old search ends at once.
      stop();
      if (now === before) return;
      later.value = null;
      error.value = null;
      if (pending.value) void resume();
    },
  );
  if (pending.value) void resume();
  onScopeDispose(stop);

  return { page, pending, searching, error, stop, resume };
}
