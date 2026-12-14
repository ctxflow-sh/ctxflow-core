import {
  useQuery,
  useQueryClient,
  type QueryClient,
  type QueryKey,
} from "@tanstack/vue-query";
import { toast } from "vue-sonner";
import {
  computed,
  getCurrentScope,
  onScopeDispose,
  ref,
  shallowReactive,
  shallowRef,
  toValue,
  watch,
  type ComputedRef,
  type MaybeRefOrGetter,
  type Ref,
  type ShallowRef,
} from "vue";
import { useRoute, useRouter, type Router } from "vue-router";
import type {
  RangeSnapshot,
  useEnvironmentView,
} from "@/composables/useEnvironmentView";
import { isAbort } from "@/lib/errors";
import { rangePhrase } from "@/lib/range";

export type EnvironmentView = Awaited<ReturnType<typeof useEnvironmentView>>;

/** How long an answer is reused when the same read is asked again (a page back, a range put back). */
const CACHE_MS = 30_000;
/** A read that took at least this long tells the user when it ends after they left the page. */
const NOTIFY_AFTER_MS = 3000;

/** The part of an oRPC procedure a window read uses: its key and its call. */
export interface WindowProcedure<TInput, TOutput> {
  queryKey: (options: { input: TInput }) => QueryKey;
  call: (input: TInput, options?: { signal?: AbortSignal }) => Promise<TOutput>;
}

/** A request on its way, shared by every read that asks for its key. */
interface Entry {
  readonly controller: AbortController;
}

/** Requests on their way, by query key. They keep running when the page is left. */
const inflight = new Map<string, Entry>();
/** How many live reads ask for each key now: a request nobody asks for any more stops. */
const askedBy = new Map<string, number>();
/** The views that are on screen. */
const liveViews = new Set<ViewReads>();

/** What the loading state of a view knows about one of its reads. */
interface ReadTrack {
  status: Ref<"idle" | "pending" | "success" | "error">;
  /** True once the read has had an answer (a later range change keeps it). */
  loadedOnce: Ref<boolean>;
  /** A read that fills in later and does not keep the view busy (the figures do not wait for it). */
  secondary: boolean;
  /** False while the view does not show what the read is for (another tab). */
  active: Ref<boolean>;
  /** The query key the read asks for now. */
  key: Ref<QueryKey>;
  /** Shows the newest answer (see `coherent`). */
  apply: () => void;
}

/** A place to come back to when the user cancels a slow read: the range, the keys that had data and what else the page keeps. */
interface RestorePoint {
  range: RangeSnapshot;
  keys: QueryKey[];
  extras: (() => void)[];
}

/**
 * The reads of one view, seen as one: the loading state (`useViewLoading`) and the "ready" note
 * (when the user left) are built on it. Make it once per page with `useViewReads`.
 */
export interface ViewReads {
  readonly label: string;
  /** The range as a phrase, for sentences ("the last 90 days"). */
  describeRange: () => string;
  readonly reads: ReadTrack[];
  /** Route of the view when its reads started, to open it again from the note. */
  path: string;
  readonly router: Router;
  /** False once the page is gone. */
  alive: boolean;
  /** Reads of the view on their way, the start of the first one, and whether one failed. */
  running: number;
  startedAt: number;
  failed: boolean;
  /** While true no read changes its key (a range is being put back in several steps). */
  readonly hold: Ref<boolean>;
  /** Every read of the view has the answer of its current key. */
  readonly coherent: ComputedRef<boolean>;
  /** The last state in which every read had its answer. */
  readonly lastGood: ShallowRef<RestorePoint | null>;
  /** Registers what a page keeps besides the range (a pager): `capture` runs at each answer, `restore` on cancel. */
  restorePoint: <S>(capture: () => S, restore: (state: S) => void) => void;
  readonly env: EnvironmentView;
}

/** The key of a request, as the map of requests holds it. */
const hashKey = (key: QueryKey): string => JSON.stringify(key);

/**
 * The reads of a page: `label` names the view in the "ready" note ("Health"). `window: "calls"`
 * for a view that reads the call window (at most 30 days), so the texts say what is read.
 */
export function useViewReads(
  label: string,
  env: EnvironmentView,
  options: { window?: "range" | "calls" } = {},
): ViewReads {
  const route = useRoute();
  const captures: (() => () => void)[] = [];
  const hold = ref(false);
  const primary = computed(() =>
    reads.reads.filter((r) => !r.secondary && r.active.value),
  );
  const coherent = computed(
    () =>
      primary.value.length > 0 &&
      primary.value.every((r) => r.status.value === "success"),
  );
  const lastGood = shallowRef<RestorePoint | null>(null);
  const reads: ViewReads = {
    label,
    describeRange: () =>
      options.window === "calls" && env.callWindowNote.value !== null
        ? rangePhrase("custom", env.callWindow.value)
        : rangePhrase(env.rangePreset.value, env.range.value),
    reads: shallowReactive([]),
    path: route.fullPath,
    router: useRouter(),
    alive: true,
    running: 0,
    startedAt: 0,
    failed: false,
    hold,
    coherent,
    lastGood,
    restorePoint(capture, restore) {
      const entry = (): (() => void) => {
        const state = capture();
        return () => restore(state);
      };
      captures.push(entry);
      if (getCurrentScope() !== undefined) {
        onScopeDispose(() => {
          const at = captures.indexOf(entry);
          if (at >= 0) captures.splice(at, 1);
        });
      }
    },
    env,
  };
  liveViews.add(reads);
  // The data shown moves to the newest answers of every read at once: a range is never shown
  // with the figures of two ranges.
  // Not while a range is put back: the reads ended with what the cache had and the view keeps what it shows.
  const applyAll = (): void => {
    if (coherent.value && !hold.value) {
      for (const read of reads.reads) read.apply();
    }
  };
  watch([coherent, hold], applyAll);
  // The place Cancel comes back to: the last time every read had the answer of its own key.
  watch(
    [coherent, () => primary.value.map((r) => hashKey(r.key.value)).join("|")],
    ([ok]) => {
      if (!ok || hold.value) return;
      lastGood.value = {
        range: env.rangeSnapshot(),
        // The reads that fill in later too: their answers must not expire while Cancel waits.
        keys: reads.reads.filter((r) => r.active.value).map((r) => r.key.value),
        extras: captures.map((capture) => capture()),
      };
    },
  );
  onScopeDispose(() => {
    reads.alive = false;
    liveViews.delete(reads);
  });
  return reads;
}

/** Counts the read of `reads` that ends: when the last one ends, tells a user who left that the view is ready. */
function settle(reads: ViewReads, outcome: "ok" | "failed" | "aborted"): void {
  reads.running -= 1;
  if (outcome === "failed") reads.failed = true;
  if (reads.running > 0 || reads.failed || outcome !== "ok") return;
  // Someone is on that page again (their reads joined this one): nothing to tell.
  const back = [...liveViews].some((v) => v !== reads && v.path === reads.path);
  if (reads.alive || back || Date.now() - reads.startedAt < NOTIFY_AFTER_MS) {
    return;
  }
  toast.success(`${reads.label} for ${reads.describeRange()} is ready`, {
    action: {
      label: "Open",
      onClick: () => void reads.router.push(reads.path),
    },
  });
}

/**
 * Stops the request of `key`, when one is on its way. The query goes back to what it held before
 * the request (the cache keeps its answer, no error).
 */
async function stopKey(queryClient: QueryClient, key: QueryKey): Promise<void> {
  const hash = hashKey(key);
  inflight.get(hash)?.controller.abort();
  inflight.delete(hash);
  await queryClient.cancelQueries({ queryKey: key, exact: true });
}

/** Stops the requests the view waits for (the user's Cancel). */
export async function cancelReads(
  reads: ViewReads,
  queryClient: QueryClient,
): Promise<void> {
  await Promise.all(
    reads.reads
      .filter((read) => read.status.value === "pending")
      .map((read) => stopKey(queryClient, read.key.value)),
  );
}

/** What a page gets from a window read. */
export interface WindowRead<TOutput> {
  /** The answer of the range on screen; null after a read that gave nothing, undefined before the first. */
  data: Readonly<ShallowRef<TOutput | null | undefined>>;
  /** The failure of the last request (null while one is on its way). */
  error: ComputedRef<Error | null>;
  status: ComputedRef<ReadTrack["status"]["value"]>;
  /** Asks again, whatever is cached or on its way. */
  refresh: () => Promise<void>;
}

/**
 * One read of a view over a window of time: `procedure` called with `input`, cached by the
 * procedure's key (the input holds the range). Going back to a range just left shows its data with
 * no request. The request keeps running when the page is left (the answer is waiting in the cache
 * when the user comes back); it stops on the user's Cancel, when the page asks for another query,
 * or on `refresh`. `data` changes together for every read of the view (never two ranges at once).
 */
export function useWindowRead<TInput, TOutput>(
  reads: ViewReads,
  options: {
    procedure: WindowProcedure<TInput, TOutput>;
    input: MaybeRefOrGetter<TInput>;
    /** Fills in later: the view does not wait for it (no skeleton, no progress). */
    secondary?: boolean;
    /** False while the view does not show what this read is for (another tab): no request, no data. */
    enabled?: MaybeRefOrGetter<boolean>;
  },
): WindowRead<TOutput> {
  const queryClient = useQueryClient();
  const route = useRoute();
  const active = computed(() => toValue(options.enabled) !== false);
  let frozen: { input: TInput; key: QueryKey } | null = null;
  const request = computed(() => {
    // Held while a range is put back: the key moves once, to its final value.
    if (reads.hold.value && frozen !== null) return frozen;
    const input = toValue(options.input);
    frozen = { input, key: options.procedure.queryKey({ input }) };
    return frozen;
  });
  const key = computed<QueryKey>(() => request.value.key);

  const query = useQuery({
    queryKey: key,
    enabled: active,
    staleTime: CACHE_MS,
    // Reads move with the range and the view: no refetch on focus or reconnect.
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    queryFn: async ({ queryKey }): Promise<TOutput> => {
      const { input } = request.value;
      const hash = hashKey(queryKey);
      // The request is ours, not the query's: leaving the page must not cancel it.
      const found = inflight.get(hash);
      const entry: Entry = found ?? { controller: new AbortController() };
      inflight.set(hash, entry);
      if (reads.running === 0) {
        reads.startedAt = Date.now();
        reads.failed = false;
        reads.path = route.fullPath;
      }
      reads.running += 1;
      let outcome: "ok" | "failed" | "aborted" = "failed";
      try {
        const value = await options.procedure.call(input, {
          signal: entry.controller.signal,
        });
        outcome = "ok";
        return value;
      } catch (error) {
        if (isAbort(error)) outcome = "aborted";
        throw error;
      } finally {
        if (inflight.get(hash) === entry) inflight.delete(hash);
        settle(reads, outcome);
      }
    },
  });

  const status = computed<ReadTrack["status"]["value"]>(() => {
    if (!active.value) return "idle";
    if (query.isFetching.value) return "pending";
    if (query.isError.value) return "error";
    return query.isSuccess.value ? "success" : "idle";
  });
  const track: ReadTrack = {
    status: status as Ref<ReadTrack["status"]["value"]>,
    loadedOnce: ref(false),
    secondary: options.secondary === true,
    active,
    key,
    apply: () => undefined,
  };

  // What the page reads: the newest answer, moved together with the other reads of the view.
  const shown = shallowRef<TOutput | null | undefined>(undefined);
  track.apply = () => {
    shown.value = query.data.value ?? null;
  };
  watch(query.data, () => {
    if (reads.hold.value) return;
    if (track.secondary || !track.loadedOnce.value || reads.coherent.value) {
      track.apply();
    }
  });
  watch(
    status,
    (now) => {
      if (now === "success") track.loadedOnce.value = true;
    },
    { flush: "sync", immediate: true },
  );
  // Counts who asks for each key; the request of a key nobody asks for any more stops.
  watch(
    key,
    (now, before) => {
      const hash = hashKey(now);
      askedBy.set(hash, (askedBy.get(hash) ?? 0) + 1);
      if (before !== undefined) {
        const old = hashKey(before);
        const left = Math.max((askedBy.get(old) ?? 1) - 1, 0);
        askedBy.set(old, left);
        if (left === 0 && inflight.has(old)) void stopKey(queryClient, before);
      }
    },
    { flush: "sync", immediate: true },
  );
  reads.reads.push(track);
  onScopeDispose(() => {
    // A read of a part of the view that goes away (a tab) is no longer part of the view.
    const at = reads.reads.indexOf(track);
    if (at >= 0) reads.reads.splice(at, 1);
    const hash = hashKey(key.value);
    askedBy.set(hash, Math.max((askedBy.get(hash) ?? 1) - 1, 0));
  });

  /** Asks again, whatever is cached or on its way. */
  async function refresh(): Promise<void> {
    await stopKey(queryClient, key.value);
    await query.refetch();
  }

  // Like a new request clears the error of the last one.
  const error = computed(() =>
    query.isFetching.value ? null : query.error.value,
  );

  return {
    data: shown,
    error,
    status,
    refresh,
  };
}
