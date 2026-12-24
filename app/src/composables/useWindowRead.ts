import {
  keepPreviousData,
  useQuery,
  useQueryClient,
  type QueryFunction,
  type QueryFunctionContext,
  type QueryKey,
  type SkipToken,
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
  EnvironmentView,
  RangeSnapshot,
} from "@/composables/useEnvironmentView";
import { isAbort } from "@/lib/errors";
import { rangePhrase } from "@/lib/range";

export type { EnvironmentView };

/** How long an answer is reused when the same read is asked again (a page back, a range put back). */
const CACHE_MS = 30_000;
/** A read that took at least this long tells the user when it ends after they left the page. */
const NOTIFY_AFTER_MS = 3000;

/** The state of a read as the loading state of a view sees it. */
export type ReadStatus = "idle" | "pending" | "success" | "error";

/** A request on its way, so the user's Cancel can stop it. */
interface Entry {
  readonly controller: AbortController;
}

/** Requests on their way, by query key. */
const inflight = new Map<string, Entry>();
/** The views that are on screen. */
const liveViews = new Set<ViewReads>();

/** What the loading state of a view knows about one of its reads. */
interface ReadTrack {
  status: Ref<ReadStatus>;
  /** True once the read has had an answer (a later range change keeps it). */
  loadedOnce: Ref<boolean>;
  /** A read that fills in later and does not keep the view busy (the figures do not wait for it). */
  readonly secondary: boolean;
  /** False while the view does not show what the read is for (another tab). */
  active: Ref<boolean>;
  /** The cache key the read asks for now. */
  key: Ref<string>;
  /** The query key the read asks for now. */
  queryKey: Ref<QueryKey>;
  /** Shows the newest answer (see `coherent`). */
  apply: () => void;
  /** The read shows the answer of a key it no longer asks for. */
  stale: ComputedRef<boolean>;
  /** Drops the answer on screen: the read failed and its part of the view says so. */
  clear: () => void;
  /** The read ended for the key it asks for: it failed, or its answer is here. */
  answered: () => boolean;
  /** Blockwise: shows an answer that was waiting, when it can show alone now. */
  fill: () => void;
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
  /** The requests this view waits for. */
  readonly active: Set<Entry>;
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
  /** Every read of the view has ended, with an answer or a failure. */
  readonly settled: ComputedRef<boolean>;
  /** Each part of the view fills with its own read (see `useViewReads`). */
  readonly blockwise: boolean;
  /** The last state in which every read had its answer. */
  readonly lastGood: ShallowRef<RestorePoint | null>;
  /** Registers what a page keeps besides the range (a pager): `capture` runs at each answer, `restore` on cancel. */
  restorePoint: <S>(capture: () => S, restore: (state: S) => void) => void;
  readonly env: EnvironmentView;
}

/**
 * The reads of a page: `label` names the view in the "ready" note ("Overview"). `window: "calls"`
 * for a view that reads the call window (at most 30 days), so the texts say what is read.
 *
 * `blockwise` for a view whose parts fill and fail on their own: a first answer shows at once,
 * a range change still applies to every part together, and a failed read holds back no other.
 */
export function useViewReads(
  label: string,
  env: EnvironmentView,
  options: { window?: "range" | "calls"; blockwise?: boolean } = {},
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
  const settled = computed(
    () =>
      primary.value.length > 0 &&
      primary.value.every(
        (r) => r.status.value === "success" || r.status.value === "error",
      ),
  );
  const blockwise = options.blockwise === true;
  const lastGood = shallowRef<RestorePoint | null>(null);
  const reads: ViewReads = {
    label,
    describeRange: () =>
      options.window === "calls" && env.callWindowNote.value !== null
        ? rangePhrase("custom", env.callWindow.value)
        : rangePhrase(env.rangePreset.value, env.range.value),
    reads: shallowReactive([]),
    active: new Set(),
    path: route.fullPath,
    router: useRouter(),
    alive: true,
    running: 0,
    startedAt: 0,
    failed: false,
    hold,
    coherent,
    settled,
    blockwise,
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
  const ready = blockwise ? settled : coherent;
  const applyAll = (): void => {
    if (!ready.value || hold.value) return;
    for (const read of reads.reads) {
      if (read.status.value === "error") read.clear();
      else read.apply();
    }
  };
  watch([ready, hold], applyAll);
  // Blockwise: the parts on screen that show an older key change together once all of them answered, without
  // waiting for a part that has nothing on screen yet. Then every answer that was waiting shows.
  if (blockwise) {
    watch(
      () => reads.reads.map((r) => `${r.status.value}:${r.stale.value}`).join(),
      () => {
        if (hold.value) return;
        const outdated = primary.value.filter((r) => r.stale.value);
        if (outdated.length > 0 && outdated.every((r) => r.answered())) {
          for (const read of outdated) {
            if (read.status.value === "error") read.clear();
            else read.apply();
          }
        }
        for (const read of primary.value) read.fill();
      },
    );
  }
  // The place Cancel comes back to: the last time every read had the answer of its own key. A blockwise
  // view shows the answers it has beside a failed read, so one answer is enough once every read ended.
  const restorable = computed(() =>
    blockwise
      ? settled.value && primary.value.some((r) => r.status.value === "success")
      : coherent.value,
  );
  watch(
    [restorable, () => primary.value.map((r) => r.key.value).join("|")],
    ([ok]) => {
      if (!ok || hold.value) return;
      lastGood.value = {
        range: env.rangeSnapshot(),
        // The reads that fill in later too: their answers must not expire while Cancel waits.
        keys: reads.reads
          .filter((r) => r.active.value)
          .map((r) => r.queryKey.value),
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

/** Stops every request on its way: what was asked for an account or organization that is gone. */
export function abortWindowReads(): void {
  for (const entry of inflight.values()) entry.controller.abort();
  inflight.clear();
}

/** The view stops waiting for `entry` and the request stops. */
function release(reads: ViewReads, entry: Entry): void {
  reads.active.delete(entry);
  entry.controller.abort();
}

/** Stops the requests the view waits for (the user's Cancel). */
export function cancelReads(reads: ViewReads): void {
  for (const entry of [...reads.active]) release(reads, entry);
}

/** The state of a read from the state of its query: nothing asked yet, on its way, answered or failed. */
function readStatus(
  active: boolean,
  query: { fetchStatus: Ref<string>; status: Ref<string> },
): ReadStatus {
  if (!active) return "idle";
  if (query.fetchStatus.value === "fetching") return "pending";
  if (query.status.value === "success") return "success";
  return query.status.value === "error" ? "error" : "idle";
}

/** The options of one read: what a generated `<operation>Options({ path, query })` returns. */
interface WindowQuery<T, K extends QueryKey> {
  queryKey: MaybeRefOrGetter<K>;
  queryFn?: QueryFunction<T, K> | SkipToken;
}

/**
 * One read of a view over a window of time (the generated query options of an operation, with the
 * range in its parameters). It does not block the page: the page renders at once and shows its loading
 * state. The answer is cached by procedure + input, so going back to a range just left shows its
 * data with no request. The request keeps running when the page is left (the answer is waiting
 * in the cache when the user comes back); it stops on the user's Cancel, when the page asks for
 * another query, or on `refresh`. `data` changes together for every read of the view (never two
 * ranges at once).
 */
export function useWindowRead<T, K extends QueryKey = QueryKey>(
  reads: ViewReads,
  options: {
    query: MaybeRefOrGetter<WindowQuery<T, K>>;
    /**
     * Fills in later: the view does not wait for it (no skeleton, no progress). May change with what
     * the view shows; a blockwise view then drops the answer of an older key.
     */
    secondary?: MaybeRefOrGetter<boolean>;
    /** False while the view does not show what this read is for (another tab): no request, no data. */
    enabled?: MaybeRefOrGetter<boolean>;
  },
): {
  data: ShallowRef<T | null | undefined>;
  error: ComputedRef<Error | null>;
  status: Ref<ReadStatus>;
  refresh: () => Promise<void>;
} {
  const queryClient = useQueryClient();
  const route = useRoute();
  const active = computed(
    () => toValue(options.enabled) !== false && reads.env.ready.value,
  );
  let frozen: WindowQuery<T, K> | null = null;
  const built = computed<WindowQuery<T, K>>(() => {
    // Held while a range is put back: the key moves once, to its final value.
    if (reads.hold.value && frozen !== null) return frozen;
    frozen = toValue(options.query);
    return frozen;
  });
  // The state of the environment is part of the key: what was read before its first data is
  // stale after it, and a read still on its way must not be joined across that change.
  const queryKey = computed<QueryKey>(() => [
    ...toValue(built.value.queryKey),
    reads.env.state.value,
  ]);
  const key = computed(() => JSON.stringify(queryKey.value));
  const status = ref<ReadStatus>("idle");
  const shownKey = shallowRef<string | null>(null);
  const track: ReadTrack = {
    status,
    loadedOnce: ref(false),
    get secondary() {
      return toValue(options.secondary) === true;
    },
    active,
    key,
    queryKey,
    apply: () => undefined,
    stale: computed(
      () => shownKey.value !== null && shownKey.value !== key.value,
    ),
    clear: () => undefined,
    answered: () => false,
    fill: () => undefined,
  };
  let current: { key: string; entry: Entry } | null = null;

  const query = useQuery(
    computed(() => ({
      queryKey: queryKey.value,
      enabled: active.value,
      staleTime: CACHE_MS,
      retry: false,
      placeholderData: keepPreviousData,
      queryFn: async (
        ctx: QueryFunctionContext<QueryKey>,
      ): Promise<T | null> => {
        const k = key.value;
        if (current !== null && current.key !== k) {
          release(reads, current.entry);
        }
        const entry: Entry = { controller: new AbortController() };
        inflight.set(k, entry);
        reads.active.add(entry);
        current = { key: k, entry };
        if (reads.running === 0) {
          reads.startedAt = Date.now();
          reads.failed = false;
          reads.path = route.fullPath;
        }
        reads.running += 1;
        let outcome: "ok" | "failed" | "aborted" = "failed";
        try {
          // Not `{ ...ctx }`: reading the `signal` getter of the context makes query-core cancel
          // (and revert) the query when its last observer leaves, losing the answer.
          const fetchPage = built.value.queryFn;
          if (typeof fetchPage !== "function") {
            throw new Error("A window read needs a query function");
          }
          const value = await fetchPage({
            client: ctx.client,
            queryKey: toValue(built.value.queryKey),
            meta: ctx.meta,
            signal: entry.controller.signal,
          });
          outcome = "ok";
          return value;
        } catch (error) {
          if (!isAbort(error)) throw error;
          // Cancelled by the user or by a newer query: not a failure. The read ends with what the
          // cache holds for its key.
          outcome = "aborted";
          const cached = queryClient.getQueryData<T>(ctx.queryKey);
          if (cached === undefined) throw error;
          return cached;
        } finally {
          if (inflight.get(k) === entry) inflight.delete(k);
          reads.active.delete(entry);
          settle(reads, outcome);
        }
      },
    })),
  );

  // What the page reads: the newest answer, moved together with the other reads of the view.
  const shown = shallowRef<T | null | undefined>(undefined);
  track.apply = () => {
    // The answer of the key before this one stays as it is until the new one lands.
    if (reads.blockwise && query.isPlaceholderData.value) return;
    shown.value = query.data.value;
    shownKey.value = shown.value === undefined ? null : key.value;
  };
  track.clear = () => {
    shown.value = undefined;
    shownKey.value = null;
  };
  /** A block fills alone only while no other block shows the figures of an older key. */
  const fillsAlone = (): boolean =>
    status.value === "success" &&
    reads.reads.every((r) => r === track || r.secondary || !r.stale.value);
  const arrived = (): boolean =>
    status.value === "success" &&
    !query.isPlaceholderData.value &&
    query.data.value !== undefined;
  track.answered = () => status.value === "error" || arrived();
  track.fill = () => {
    if (arrived() && shownKey.value !== key.value && fillsAlone()) {
      track.apply();
    }
  };
  if (reads.blockwise) {
    // Never the figures of an older range beside the others: a read the view does not wait for drops them.
    watch(
      () => track.secondary && track.stale.value,
      (outdated) => {
        if (outdated) track.clear();
      },
    );
  }
  /** A new answer shows now, or later together with the others. */
  const applies = (): boolean => {
    if (track.secondary) return true;
    if (reads.blockwise) return reads.coherent.value || fillsAlone();
    return !track.loadedOnce.value || reads.coherent.value;
  };
  watch([query.data, status], ([data], [before]) => {
    if (reads.hold.value) return;
    if (!reads.blockwise && data === before) return;
    if (applies()) track.apply();
  });
  watch(
    [query.fetchStatus, query.status, active],
    () => {
      status.value = readStatus(active.value, query);
      if (status.value === "success") track.loadedOnce.value = true;
    },
    { flush: "sync", immediate: true },
  );
  reads.reads.push(track);
  onScopeDispose(() => {
    // A read of a part of the view that goes away (a tab) is no longer part of the view.
    const at = reads.reads.indexOf(track);
    if (at >= 0) reads.reads.splice(at, 1);
  });

  /** Asks again, whatever is cached or on its way. */
  async function refresh(): Promise<void> {
    const running = inflight.get(key.value);
    // A first read still on its way is joined, not stopped: nothing else would answer it (Vue Query
    // only cancels a fetch for a query that has data).
    if (
      running !== undefined &&
      !query.isPlaceholderData.value &&
      query.data.value !== undefined
    ) {
      inflight.delete(key.value);
      running.controller.abort();
    }
    await query.refetch();
  }

  return {
    data: shown,
    error: computed(() =>
      isAbort(query.error.value) ? null : query.error.value,
    ),
    status,
    refresh,
  };
}
