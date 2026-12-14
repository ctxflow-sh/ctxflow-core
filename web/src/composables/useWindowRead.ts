import {
  hashKey,
  useQuery,
  useQueryClient,
  type QueryClient,
  type QueryFunction,
  type QueryKey,
} from "@tanstack/vue-query";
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
import { toast } from "vue-sonner";
import type {
  RangeSnapshot,
  useEnvironmentView,
} from "@/composables/useEnvironmentView";
import { isAbort } from "@/lib/errors";
import { rangePhrase } from "@/lib/range";

export type EnvironmentView = Awaited<ReturnType<typeof useEnvironmentView>>;

/** State of a read, as the loading state of a view reads it. */
export type ReadStatus = "idle" | "pending" | "success" | "error";

/** How long an answer is reused when the same read is asked again (a page back, a range put back). */
const CACHE_MS = 30_000;
/** How long an answer stays in the cache when no view shows it (Cancel can still come back to it). */
const KEEP_MS = 10 * 60_000;
/** A read that took at least this long tells the user when it ends after they left the page. */
const NOTIFY_AFTER_MS = 3000;
/** Prefix of the cache keys of these reads (the oRPC key of the call follows). */
const KEY_PREFIX = "window";

/** A contract call as a read takes it: the key and the function of `orpc.<domain>.<procedure>.queryOptions({ input })`. */
export interface WindowCall<T> {
  queryKey: QueryKey;
  queryFn: QueryFunction<T>;
}

/** The reads that wait for each request on its way (by query hash); a request nobody waits for is stopped. */
const wanted = new Map<string, Set<ReadTrack>>();
/** The controller of each request on its way (by query hash). */
const flights = new Map<string, AbortController>();
/** The views that are on screen. */
const liveViews = new Set<ViewReads>();

/** What the loading state of a view knows about one of its reads. */
interface ReadTrack {
  /** The view the read belongs to. */
  readonly reads: ViewReads;
  status: Ref<ReadStatus>;
  /** True once the read has had an answer (a later range change keeps it). */
  loadedOnce: Ref<boolean>;
  /** A read that fills in later and does not keep the view busy (the figures do not wait for it). */
  secondary: boolean;
  /** False while the view does not show what the read is for (another tab). */
  active: Ref<boolean>;
  /** The cache key the read asks for now. */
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
  readonly client: QueryClient;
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
    client: useQueryClient(),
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

/** The read stops waiting for the request of `hash`; the request stops too when no read of a view on screen waits for it. */
function release(track: ReadTrack, hash: string): void {
  const waiting = wanted.get(hash);
  waiting?.delete(track);
  if (waiting?.size === 0) wanted.delete(hash);
  const stillWanted = [...(waiting ?? [])].some((t) => t.reads.alive);
  if (!stillWanted) flights.get(hash)?.abort();
}

/** Stops the requests the view waits for (the user's Cancel). */
export function cancelReads(reads: ViewReads): void {
  for (const track of reads.reads) release(track, hashKey(track.key.value));
}

/** Marks the answers of the cache keys `keys` as recent: the cache serves them when they are asked for again. */
export function keepAnswers(
  client: QueryClient,
  keys: readonly QueryKey[],
): void {
  for (const key of keys) client.setQueryData(key, (old: unknown) => old);
}

/** What a read gives the page. */
export interface WindowRead<T> {
  /** The newest answer, moved together with the other reads of the view; null while the read is off. */
  data: ShallowRef<T | null | undefined>;
  error: ComputedRef<Error | null>;
  status: Ref<ReadStatus>;
  /** Asks again, whatever is cached or on its way. */
  refresh: () => Promise<void>;
}

/**
 * One read of a view over a window of time: a contract call (`query`: the `queryOptions` of an
 * `orpc` procedure) read through Vue Query, on the client and without blocking the page: the page
 * renders at once and shows its loading state. The answer is cached by call + input, so going back
 * to a range just left shows its data with no request. The request keeps running when the page
 * is left (the answer is waiting in the cache when the user comes back); it stops on the user's
 * Cancel, when the page asks for another query, or on `refresh`. `data` changes together for every
 * read of the view (never two ranges at once).
 */
export function useWindowRead<T>(
  reads: ViewReads,
  options: {
    /** The call: `() => orpc.<domain>.<procedure>.queryOptions({ input })`. */
    query: () => WindowCall<T>;
    /** Fills in later: the view does not wait for it (no skeleton, no progress). */
    secondary?: boolean;
    /** False while the view does not show what this read is for (another tab): no request, no data. */
    enabled?: MaybeRefOrGetter<boolean>;
  },
): WindowRead<T> {
  const route = useRoute();
  const active = computed(() => toValue(options.enabled) !== false);
  /** The call as asked now, or the last one while a range is put back (the key moves once, to its final value). */
  let frozen: WindowCall<T> | null = null;
  const call = computed(() => {
    if (reads.hold.value && frozen !== null) return frozen;
    frozen = options.query();
    return frozen;
  });
  // The state of the environment is part of the key: what was read before its first data is stale after it.
  const key = computed<QueryKey>(() => [
    KEY_PREFIX,
    ...call.value.queryKey,
    reads.env.state.value,
  ]);
  const hash = computed(() => hashKey(key.value));
  const track: ReadTrack = {
    reads,
    status: ref<ReadStatus>("idle"),
    loadedOnce: ref(false),
    secondary: options.secondary === true,
    active,
    key,
    apply: () => undefined,
  };

  /** The request of the call: it runs with its own controller, so leaving the page does not stop it. */
  const queryFn: QueryFunction<T> = async (context) => {
    const controller = new AbortController();
    const mine = hashKey(context.queryKey);
    flights.set(mine, controller);
    if (reads.running === 0) {
      reads.startedAt = Date.now();
      reads.failed = false;
      reads.path = route.fullPath;
    }
    reads.running += 1;
    let outcome: "ok" | "failed" | "aborted" = "failed";
    try {
      // The context of the call, with the signal of this read (a copy would take the one of Vue Query).
      const value = await call.value.queryFn({
        client: context.client,
        queryKey: context.queryKey,
        meta: context.meta,
        signal: controller.signal,
      });
      outcome = "ok";
      return value;
    } catch (error) {
      if (isAbort(error)) outcome = "aborted";
      throw error;
    } finally {
      if (flights.get(mine) === controller) flights.delete(mine);
      settle(reads, outcome);
    }
  };
  const query = useQuery<T, Error, T, QueryKey>(
    computed(() => ({
      queryKey: key.value,
      queryFn,
      enabled: active.value,
      staleTime: CACHE_MS,
      gcTime: KEEP_MS,
    })),
  );

  // What the page reads: the newest answer, moved together with the other reads of the view.
  const shown = shallowRef<T | null | undefined>(undefined);
  track.apply = () => {
    shown.value = active.value ? query.data.value : null;
  };
  watch([query.data, active], () => {
    if (reads.hold.value) return;
    if (track.secondary || !track.loadedOnce.value || reads.coherent.value) {
      track.apply();
    }
  });
  /** A read ended by a cancel is no failure: it has no error and waits for the key that follows. */
  const aborted = computed(() => isAbort(query.error.value));
  /** The state of the query as the loading state reads it. */
  function statusOf(): ReadStatus {
    if (query.isFetching.value) return "pending";
    if (aborted.value) return "idle";
    if (query.isError.value) return "error";
    return query.isSuccess.value ? "success" : "idle";
  }
  watch(
    [query.isFetching, query.isError, query.isSuccess, aborted],
    () => {
      const status = statusOf();
      track.status.value = status;
      if (status === "success") track.loadedOnce.value = true;
    },
    { flush: "sync", immediate: true },
  );
  watch(
    hash,
    (now, before) => {
      const waiting = wanted.get(now) ?? new Set<ReadTrack>();
      waiting.add(track);
      wanted.set(now, waiting);
      if (before !== undefined) release(track, before);
    },
    { flush: "sync", immediate: true },
  );
  reads.reads.push(track);
  onScopeDispose(() => {
    // A read of a part of the view that goes away (a tab) is no longer part of the view.
    const at = reads.reads.indexOf(track);
    if (at >= 0) reads.reads.splice(at, 1);
    // The request keeps running (the answer waits in the cache), but nobody on this page waits for it.
    wanted.get(hash.value)?.delete(track);
  });

  /** Asks again, whatever is cached or on its way. */
  async function refresh(): Promise<void> {
    flights.get(hash.value)?.abort();
    await query.refetch();
  }

  return {
    data: shown,
    error: computed(() => (aborted.value ? null : query.error.value)),
    status: track.status,
    refresh,
  };
}
