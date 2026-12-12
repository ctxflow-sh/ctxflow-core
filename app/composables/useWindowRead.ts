import { toast } from "vue-sonner";
import type { AsyncDataRequestStatus, NuxtApp } from "#app";
import type { Router } from "vue-router";
import { callWithNuxt } from "#app";
import type { RangeSnapshot } from "@/composables/useEnvironmentView";
import { isAbort } from "@/lib/errors";
import { rangePhrase } from "@/lib/range";

export type EnvironmentView = Awaited<ReturnType<typeof useEnvironmentView>>;

/** How long an answer is reused when the same read is asked again (a page back, a range put back). */
const CACHE_MS = 30_000;
/** A read that took at least this long tells the user when it ends after they left the page. */
const NOTIFY_AFTER_MS = 3000;
/** Prefix of the cache keys of these reads. */
const KEY_PREFIX = "window:";

/** The one place an untyped answer gets its type. */
function assume<T>(value: unknown): T {
  // The cache of Nuxt (`payload.data`) and the requests on their way are shared by key, so they
  // hold `unknown`; the key holds the URL, whose answer type the caller states with
  // `useWindowRead<T>`: the same trust as `useFetch<T>`.
  return value as T;
}

/** A request on its way, shared by every read that asks for its key. */
interface Entry {
  readonly promise: Promise<unknown>;
  readonly controller: AbortController;
  /** The views that wait for it. */
  readonly users: Set<ViewReads>;
}

/** When each cache key got its answer (ms). */
const answeredAt = new Map<string, number>();
/** Requests on their way, by key. */
const inflight = new Map<string, Entry>();
/** How many reads show each key now: an answer that is shown is never dropped. */
const shownBy = new Map<string, number>();
/** The views that are on screen. */
const liveViews = new Set<ViewReads>();

/** What the loading state of a view knows about one of its reads. */
interface ReadTrack {
  status: Ref<AsyncDataRequestStatus>;
  /** True once the read has had an answer (a later range change keeps it). */
  loadedOnce: Ref<boolean>;
  /** A read that fills in later and does not keep the view busy (the figures do not wait for it). */
  secondary: boolean;
  /** False while the view does not show what the read is for (another tab). */
  active: Ref<boolean>;
  /** The cache key the read asks for now. */
  key: Ref<string>;
  /** Shows the newest answer (see `coherent`). */
  apply: () => void;
}

/** A place to come back to when the user cancels a slow read: the range, the keys that had data and what else the page keeps. */
interface RestorePoint {
  range: RangeSnapshot;
  keys: string[];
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
    active: new Set(),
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
    [coherent, () => primary.value.map((r) => r.key.value).join("|")],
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

/** The view stops waiting for `entry`; the request stops too when no view that is on screen waits for it. */
function release(reads: ViewReads, entry: Entry): void {
  entry.users.delete(reads);
  reads.active.delete(entry);
  if (![...entry.users].some((v) => v.alive)) entry.controller.abort();
}

/** Stops the requests the view waits for (the user's Cancel). */
export function cancelReads(reads: ViewReads): void {
  for (const entry of [...reads.active]) release(reads, entry);
}

/** Marks the answers of the cache keys `keys` as recent: the cache serves them when they are asked for again. */
export function keepAnswers(keys: readonly string[]): void {
  const now = Date.now();
  for (const key of keys) if (answeredAt.has(key)) answeredAt.set(key, now);
}

/** Drops the answers that nobody shows, nobody waits for and nobody can cancel back to. */
function sweep(nuxt: NuxtApp): void {
  const now = Date.now();
  const kept = new Set(
    [...liveViews].flatMap((v) => v.lastGood.value?.keys ?? []),
  );
  for (const [key, at] of answeredAt) {
    if (now - at < CACHE_MS || (shownBy.get(key) ?? 0) > 0) continue;
    if (inflight.has(key) || kept.has(key)) continue;
    answeredAt.delete(key);
    void callWithNuxt(nuxt, () => clearNuxtData(key));
  }
}

/** Forgets every answer and stops every request (sign-out: the next user must not see them). */
export function clearWindowReads(nuxt: NuxtApp): void {
  for (const entry of inflight.values()) entry.controller.abort();
  inflight.clear();
  answeredAt.clear();
  void callWithNuxt(nuxt, () =>
    clearNuxtData((key) => key.startsWith(KEY_PREFIX)),
  );
}

/**
 * One read of a view over a window of time (`$fetch` of `url` with `query`), on the client only
 * and without blocking the page: the page renders at once and shows its loading state. The answer
 * is cached by url + query, so going back to a range just left shows its data with no request.
 * The request keeps running when the page is left (the answer is waiting in the cache when the
 * user comes back); it stops on the user's Cancel, when the page asks for another query, or on
 * `refresh`. `data` changes together for every read of the view (never two ranges at once).
 */
export function useWindowRead<T>(
  reads: ViewReads,
  options: {
    url: string;
    query?: MaybeRefOrGetter<Record<string, unknown> | undefined>;
    /** Fills in later: the view does not wait for it (no skeleton, no progress). */
    secondary?: boolean;
    /** False while the view does not show what this read is for (another tab): no request, no data. */
    enabled?: MaybeRefOrGetter<boolean>;
  },
) {
  const nuxt = useNuxtApp();
  const route = useRoute();
  const active = computed(() => toValue(options.enabled) !== false);
  let frozen: string | null = null;
  const key = computed(() => {
    // Held while a range is put back: the key moves once, to its final value.
    if (reads.hold.value && frozen !== null) return frozen;
    frozen = active.value
      ? // The state of the environment is part of the key: what was read before its first data is stale after it.
        `${KEY_PREFIX}${options.url}:${reads.env.state.value}:${JSON.stringify(toValue(options.query) ?? {})}`
      : `${KEY_PREFIX}${options.url}:off`;
    return frozen;
  });
  const status = ref<AsyncDataRequestStatus>("idle");
  const track: ReadTrack = {
    status,
    loadedOnce: ref(false),
    secondary: options.secondary === true,
    active,
    key,
    apply: () => undefined,
  };
  let current: { key: string; entry: Entry } | null = null;

  /** The request of `k`: the one on its way, or a new one. */
  function join(k: string): Entry {
    const found = inflight.get(k);
    const entry: Entry =
      found ??
      (() => {
        const controller = new AbortController();
        const promise = $fetch<unknown>(options.url, {
          query: toValue(options.query),
          signal: controller.signal,
        }).finally(() => {
          if (inflight.get(k)?.controller === controller) inflight.delete(k);
        });
        return { promise, controller, users: new Set<ViewReads>() };
      })();
    inflight.set(k, entry);
    entry.users.add(reads);
    reads.active.add(entry);
    return entry;
  }

  const asyncData = useAsyncData<T | null>(
    () => key.value,
    async (app) => {
      const k = key.value;
      if (!active.value) return null;
      if (current !== null && current.key !== k) release(reads, current.entry);
      const entry = join(k);
      current = { key: k, entry };
      if (reads.running === 0) {
        reads.startedAt = Date.now();
        reads.failed = false;
        reads.path = route.fullPath;
      }
      reads.running += 1;
      let outcome: "ok" | "failed" | "aborted" = "failed";
      try {
        const value = assume<T>(await entry.promise);
        // Written here too, so the answer is kept when the page is already gone.
        app.payload.data[k] = value;
        answeredAt.set(k, Date.now());
        sweep(app);
        outcome = "ok";
        return value;
      } catch (error) {
        if (!isAbort(error)) throw error;
        // Cancelled by the user or by a newer query: not a failure. The read ends with what the
        // cache holds for its key (Nuxt drops it when the key has moved on).
        outcome = "aborted";
        return assume<T | null>(app.payload.data[k] ?? null);
      } finally {
        entry.users.delete(reads);
        reads.active.delete(entry);
        settle(reads, outcome);
      }
    },
    {
      lazy: true,
      server: false,
      getCachedData: (k, app, { cause }) => {
        // `refresh()` asks again, whatever is cached.
        if (cause === "refresh:manual") return undefined;
        const at = answeredAt.get(k);
        if (at === undefined || Date.now() - at >= CACHE_MS) return undefined;
        return assume<T | null | undefined>(app.payload.data[k]);
      },
    },
  );

  // What the page reads: the newest answer, moved together with the other reads of the view.
  const shown = shallowRef<T | null | undefined>(undefined);
  track.apply = () => {
    shown.value = asyncData.data.value;
  };
  watch(asyncData.data, () => {
    if (reads.hold.value) return;
    if (track.secondary || !track.loadedOnce.value || reads.coherent.value) {
      track.apply();
    }
  });
  watch(
    asyncData.status,
    (now) => {
      status.value = now;
      if (now === "success") track.loadedOnce.value = true;
    },
    { flush: "sync", immediate: true },
  );
  watch(
    key,
    (now, before) => {
      shownBy.set(now, (shownBy.get(now) ?? 0) + 1);
      if (before !== undefined) {
        shownBy.set(before, Math.max((shownBy.get(before) ?? 1) - 1, 0));
      }
      sweep(nuxt);
    },
    { flush: "sync", immediate: true },
  );
  reads.reads.push(track);
  onScopeDispose(() => {
    // A read of a part of the view that goes away (a tab) is no longer part of the view.
    const at = reads.reads.indexOf(track);
    if (at >= 0) reads.reads.splice(at, 1);
    shownBy.set(key.value, Math.max((shownBy.get(key.value) ?? 1) - 1, 0));
  });

  /** Asks again, whatever is cached or on its way. */
  async function refresh(): Promise<void> {
    const running = inflight.get(key.value);
    if (running !== undefined) {
      release(reads, running);
      inflight.delete(key.value);
    }
    await asyncData.refresh();
  }

  return {
    data: shown,
    error: asyncData.error,
    status: asyncData.status,
    refresh,
  };
}
