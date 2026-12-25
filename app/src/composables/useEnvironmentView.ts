import { isEnvironmentRead } from "@/lib/api-client";
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useDocumentVisibility, useIntervalFn } from "@vueuse/core";
import {
  computed,
  getCurrentScope,
  ref,
  watch,
  nextTick,
  type ComputedRef,
  type Ref,
} from "vue";
import { useRoute, useRouter, type LocationQuery } from "vue-router";
import { toast } from "vue-sonner";
import { noIgnoredAttributes, type SignalId } from "#shared/capabilities";
import { MAX_WINDOW_MS } from "#shared/call-operations";
import { useActiveEnvironment } from "@/composables/useActiveEnvironment";
import { useEnvironmentStatus } from "@/composables/useEnvironmentStatus";
import { useProjectEnvironments } from "@/composables/useProjectEnvironments";
import { readCookie, writeCookie } from "@/lib/cookie";
import { errorStatus, isNotFound, ApiError } from "@/lib/errors";
import { environmentKeysPath, environmentPath } from "@/lib/nav";
import {
  DEFAULT_RANGE_PRESET,
  fromDateInput,
  isoBound,
  presetFrom,
  rangePresetOf,
  rangeText,
  type RangePreset,
} from "@/lib/range";
import { hasSignals, missingSignals } from "@/lib/signals";
import {
  getEnvironmentCapabilitiesOptions,
  getIngestMetricsOptions,
  listApiKeysOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { AnalyticsEnvironmentCapabilitiesBody as EnvironmentCapabilities } from "@/generated/api/types.gen";

/** `ms` rounded down to the minute. */
const floorToMinute = (ms: number): number => ms - (ms % 60_000);

/** How often an environment without data looks for its first spans. */
const POLL_MS = 5000;

/**
 * A range with no time in it: the ingest read says whether the environment received any span at all, whatever
 * the range, so this asks only that and computes over no span.
 */
const NO_RANGE = {
  from: "1970-01-01T00:00:00.000Z",
  to: "1970-01-01T00:00:00.001Z",
};

const RANGE_COOKIE = "ctxflow-range";
const RANGE_COOKIE_MAX_AGE = 60 * 60 * 24 * 365;

/** A range as the user left it: what `restoreRange` puts back. */
export interface RangeSnapshot {
  query: LocationQuery;
  anchor: number;
  cookie: unknown;
}

/** What the environment has received: no key traffic, a key but no span yet, or data. */
type EnvironmentState = "empty" | "waiting" | "ready";

/**
 * The failure a detail page shows as a whole-page error: the environment's own, else the page's
 * read when the entity does not exist (404). Other read failures stay inline.
 */
export function pageFailure(
  view: { error: Readonly<Ref<unknown>> },
  error: Readonly<Ref<unknown>>,
): ComputedRef<unknown> {
  return computed(
    () => view.error.value ?? (isNotFound(error.value) ? error.value : null),
  );
}

/** What `useEnvironmentView` returns. */
export type EnvironmentView = ReturnType<typeof useEnvironmentView>;

/**
 * Context of an environment-scoped data view (`/projects/:id/environments/:environmentId/...`):
 * route ids, the environment, its signals (views say what is missing instead of showing zeros),
 * the empty / waiting state and the range (`?range=`, or `?from=&to=`). While the environment
 * loads, `pending` is true; an environment that is not in the caller's project (or any failed
 * load) is `error`, which a page shows through `QueryState`.
 *
 * `anySpan`: any span received makes the environment `ready`, also one that carries no signal (for
 * a view that has something to say about such spans).
 */
export function useEnvironmentView(options: { anySpan?: boolean } = {}) {
  const route = useRoute();
  const router = useRouter();
  const queryClient = useQueryClient();
  const projectId = String(route.params.id);
  const environmentId = String(route.params.environmentId);
  const activeEnvironment = useActiveEnvironment();
  // The range the user picked last, and the instant presets count back from.
  // Each page keeps its own anchor: a client navigation reads up to now.
  const rangeCookie = ref<unknown>(readCookie(RANGE_COOKIE));
  const rangeAnchor = ref(floorToMinute(Date.now()));

  const environments = useProjectEnvironments(projectId);
  const capsQuery = useQuery(
    getEnvironmentCapabilitiesOptions({ path: { environmentId } }),
  );
  // Needs `apiKey:read`; a role without it gets no keys, which reads as "no key".
  const keysQuery = useQuery({
    ...listApiKeysOptions({ path: { projectId, environmentId } }),
    retry: false,
  });
  const keys = computed(() => keysQuery.data.value ?? []);
  const { refresh: refreshStatus } = useEnvironmentStatus(environmentId, null);

  const row = computed(() =>
    environments.data.value?.find((e) => e.id === environmentId),
  );
  const hasSignal = computed(
    () => capsQuery.data.value?.signals.some((s) => s.present) === true,
  );
  // Only asked when no signal answers for it.
  const spansWanted = computed(
    () =>
      options.anySpan === true &&
      capsQuery.data.value !== undefined &&
      !hasSignal.value,
  );
  const spansQuery = useQuery(
    computed(() => ({
      ...getIngestMetricsOptions({
        path: { environmentId },
        query: NO_RANGE,
      }),
      enabled: spansWanted.value,
    })),
  );
  const hasSpan = computed(() => {
    // A disabled query still gives the cached answer of another view.
    if (options.anySpan !== true) return false;
    const status = spansQuery.data.value?.total.spans.status;
    return status !== undefined && status !== "unavailable";
  });
  /** The page is `ready` only because of spans: none of them gave a signal yet. */
  const spansOnly = computed(() => !hasSignal.value && hasSpan.value);
  const pending = computed(
    () =>
      (environments.data.value === null && environments.error.value === null) ||
      (capsQuery.data.value === undefined && capsQuery.error.value === null) ||
      // Until this view's own first answer or failure (a cached failure is not one); a later check
      // never brings the skeleton back.
      (spansWanted.value &&
        spansQuery.data.value === undefined &&
        !spansQuery.isFetchedAfterMount.value) ||
      // The keys decide `waiting` or `empty`: wait for them (data or error) so the reads start once.
      (keysQuery.data.value === undefined &&
        !keysQuery.isFetchedAfterMount.value),
  );
  // A missing project or environment is a 404; any other failure is an error the user can retry.
  const error = computed<unknown>(() => {
    // With `anySpan` the signals are also polled under a view on screen: a failed poll keeps it.
    const capsFailure =
      options.anySpan === true && capsQuery.data.value !== undefined
        ? null
        : capsQuery.error.value;
    const failure = environments.error.value ?? capsFailure;
    if (failure !== null) {
      return isNotFound(failure)
        ? new ApiError("NOT_FOUND", {
            status: 404,
            message: "Environment not found",
          })
        : new ApiError("INTERNAL_SERVER_ERROR", {
            status: errorStatus(failure) ?? 502,
            message: "Could not load the environment",
          });
    }
    if (environments.data.value !== null && row.value === undefined) {
      return new ApiError("NOT_FOUND", {
        status: 404,
        message: "Environment not found",
      });
    }
    return null;
  });
  /** True once the environment, its signals and its keys are loaded: the reads of a view wait for it. */
  const ready = computed(() => !pending.value && error.value === null);
  // The last environment viewed, for the sidebar, once it is known to be the caller's.
  watch(
    ready,
    (ok) => {
      if (ok) activeEnvironment.set({ projectId, environmentId });
    },
    { immediate: true },
  );
  // Follows the shared environments key, so a rename (or any refresh) reaches the views at once.
  const environment = computed(() => row.value);

  const capabilities = computed<EnvironmentCapabilities>(
    () =>
      capsQuery.data.value ?? {
        environmentId,
        signals: [],
        derived: [],
        ignoredAttributes: noIgnoredAttributes(),
      },
  );
  const state = computed<EnvironmentState>(() => {
    if (hasSignal.value || hasSpan.value) return "ready";
    return keys.value.some((k) => k.revokedAt === null) ? "waiting" : "empty";
  });

  /** Reloads the signals and the keys: the "check again" action. The status line has its own poller (the shell). */
  async function recheck(): Promise<void> {
    await Promise.all([
      capsQuery.refetch(),
      keysQuery.refetch(),
      ...(spansWanted.value && !hasSpan.value ? [spansQuery.refetch()] : []),
    ]);
  }
  /** Reads the environment again after a failed load. */
  async function reload(): Promise<void> {
    await Promise.all([environments.reload(), capsQuery.refetch()]);
  }

  /**
   * Runs `run` when the first data arrives while the page watches the loaded environment: the
   * previous state was observed with the environment ready and not yet "ready". A cold load of an
   * environment that already has data (state moves on when its signals arrive) is not that.
   * It also runs, with `notice` false, when the first signal reaches a page that was "ready" only
   * because of spans.
   */
  function onFirstData(run: (notice: boolean) => void): void {
    watch(
      [ready, state, hasSignal],
      ([isReady, now, signal], [wasReady, before, hadSignal]) => {
        if (!isReady || !wasReady || now !== "ready") return;
        if (before !== "ready") run(true);
        else if (signal && !hadSignal) run(false);
      },
    );
  }

  // Until the first signal lands the page asks again by itself, and says so when data arrives.
  // Registered in the scope of the page, so leaving it stops the polling and the toast.
  const scope = getCurrentScope();
  scope?.run(() => {
    const poll = useIntervalFn(() => void recheck(), POLL_MS, {
      immediate: false,
    });
    const visibility = useDocumentVisibility();
    /** Polls only while there is no data, or no signal yet, and the tab is visible. */
    const sync = (): void => {
      if (
        ready.value &&
        (state.value !== "ready" || !hasSignal.value) &&
        visibility.value === "visible"
      )
        poll.resume();
      else poll.pause();
    };
    sync();
    watch([visibility, ready], sync);
    watch([state, hasSignal], sync);
    onFirstData((notice) => {
      // What was read before the first data is stale; the views read again.
      void queryClient.invalidateQueries({
        predicate: (query) => isEnvironmentRead(query.queryKey, environmentId),
        refetchType: "none",
      });
      // The status line moves on with the data without waiting for its own poll.
      void refreshStatus();
      if (notice) toast.success("The first data has arrived.");
    });
  });

  /** Runs `refreshers` when the environment gets its first data: the page requests made before are stale. */
  function refreshWhenReady(...refreshers: (() => Promise<unknown>)[]): void {
    onFirstData(() => {
      // The first data is newer than the range the page asked for: move its end to now. That
      // refetches every read whose query follows the range; when the range did not move (a
      // custom one), the refreshers do it.
      const keyBefore = rangeKey.value;
      rangeAnchor.value = floorToMinute(Date.now());
      if (rangeKey.value === keyBefore) {
        void Promise.all(refreshers.map((r) => r()));
      }
    });
  }

  /** True while `restoreRange` runs: a pager or a list must keep its position then. */
  const restoring = ref(false);

  /** `?from=&to=` of the URL when both are valid and in order (a custom range); null otherwise. */
  const explicit = computed<{ from: string; to: string } | null>(() => {
    const from = isoBound(
      typeof route.query.from === "string" ? route.query.from : undefined,
    );
    const to = isoBound(
      typeof route.query.to === "string" ? route.query.to : undefined,
    );
    // A half range, an invalid bound or an empty range is ignored: the API would answer 400.
    return from !== undefined &&
      to !== undefined &&
      Date.parse(from) < Date.parse(to)
      ? { from, to }
      : null;
  });
  /**
   * The range picker: `?from&to` win (`custom`), else `?range=`, else the one the user picked last
   * (cookie), else 30 days. A value that is not a preset (an old `all` or `24h`) counts as none.
   */
  const rangePreset = computed<RangePreset | "custom">(() => {
    if (explicit.value !== null) return "custom";
    return (
      rangePresetOf(route.query.range) ??
      rangePresetOf(rangeCookie.value) ??
      DEFAULT_RANGE_PRESET
    );
  });
  /** `from` and `to` of the page, ISO 8601, passed to the API as the slice: a preset ends at the anchor. */
  const range = computed<{ from: string; to: string }>(() => {
    if (explicit.value !== null) return explicit.value;
    const preset = rangePresetOf(rangePreset.value) ?? DEFAULT_RANGE_PRESET;
    // The end of the anchor's minute, so what arrived in that minute is inside the range; the
    // preset lasts exactly its length.
    const end = rangeAnchor.value + 60_000;
    return {
      from: presetFrom(preset, end),
      to: new Date(end).toISOString(),
    };
  });

  /** The URL query without the range, the cursors and the trails: what a new range starts from. */
  function queryWithoutRange(): Record<string, unknown> {
    return Object.fromEntries(
      Object.entries(route.query).filter(
        ([key]) =>
          key !== "range" &&
          key !== "from" &&
          key !== "to" &&
          key !== "cursor" &&
          !key.endsWith("_trail") &&
          !key.endsWith("cursor"),
      ),
    );
  }

  /** Remembers the picked preset for the next visits (a year). */
  function rememberRange(value: unknown): void {
    rangeCookie.value = value;
    writeCookie(RANGE_COOKIE, value, RANGE_COOKIE_MAX_AGE);
  }

  /** Picks a preset: remembered for the next visits and written in the URL (cursors reset). */
  async function setRange(preset: RangePreset): Promise<void> {
    rememberRange(preset);
    rangeAnchor.value = floorToMinute(Date.now());
    await router.push({ query: { ...queryWithoutRange(), range: preset } });
  }

  /** The range as the user left it: URL query, anchor and remembered preset (see `restoreRange`). */
  function rangeSnapshot(): RangeSnapshot {
    return {
      query: { ...route.query },
      anchor: rangeAnchor.value,
      cookie: rangeCookie.value,
    };
  }

  /**
   * Puts a range back as `rangeSnapshot` saw it: the URL is replaced (no new history entry), the
   * anchor and the remembered preset return. `alsoRestore` runs first (a pager's position).
   * The reads of the view must be held meanwhile (`ViewReads.hold`): this changes the range in
   * several steps. `restoring` is true meanwhile (pagers must not reset).
   */
  async function restoreRange(
    snapshot: RangeSnapshot,
    alsoRestore?: () => void,
  ): Promise<void> {
    restoring.value = true;
    try {
      alsoRestore?.();
      rememberRange(snapshot.cookie);
      rangeAnchor.value = snapshot.anchor;
      await router.replace({ query: snapshot.query });
      await nextTick();
    } finally {
      restoring.value = false;
    }
  }

  /**
   * Picks a custom range of whole days, `YYYY-MM-DD` both (the last day is included): written as
   * `?from&to` in the URL (cursors reset). Not remembered: the cookie keeps presets only.
   */
  async function setCustomRange(fromDay: string, toDay: string): Promise<void> {
    const from = fromDateInput(fromDay, "from");
    const to = fromDateInput(toDay, "to");
    if (from === "" || to === "") return;
    await router.push({ query: { ...queryWithoutRange(), from, to } });
  }

  /**
   * The range as the `from` and `to` the call views require: both bounds, at most 30 days
   * apart. A range that is longer keeps the last 30 days before its end.
   */
  const callWindow = computed(() => {
    const { from, to } = range.value;
    const floor = new Date(Date.parse(to) - MAX_WINDOW_MS).toISOString();
    return { from: Date.parse(from) > Date.parse(floor) ? from : floor, to };
  });

  /**
   * Says it when `callWindow` cut the range the user asked for (longer than 30 days); null
   * otherwise. `shows` names what reads the window: "This range is longer than 30 days:
   * {shows} the last 30 days of it."
   */
  function windowNote(shows: string): string | null {
    const { from, to } = range.value;
    if (Date.parse(to) - Date.parse(from) <= MAX_WINDOW_MS) return null;
    const shown = rangeText(callWindow.value.from, callWindow.value.to);
    const suffix = shown === null ? "" : " (" + shown + ")";
    return `This range is longer than 30 days: ${shows} the last 30 days of it${suffix}.`;
  }

  const callWindowNote = computed(() => windowNote("the call views show"));

  /** The range as a string: watch this, not `range` (a new object on every query change, cursors included). */
  const rangeKey = computed(() => `${range.value.from}|${range.value.to}`);

  const environmentName: ComputedRef<string> = computed(
    () => environment.value?.name ?? "",
  );

  return {
    projectId,
    environmentId,
    /** True while the environment and its signals load. */
    pending,
    /** The failure of the load (a 404 for an environment that is not the caller's), null when there is none. */
    error,
    /** True once the environment is loaded: a view's reads wait for it. */
    ready,
    /** Reads the environment again after a failed load. */
    reload,
    /** The environment row, always the latest one of the shared environments key; undefined while it loads. */
    environment,
    /** Current name of the environment (changes after a rename); empty while it loads. */
    environmentName,
    /** Reads the project's environments again into the shared key (after a rename). */
    reloadEnvironments: environments.reload,
    caps: capabilities,
    state,
    spansOnly,
    /** API keys of the environment (empty without `apiKey:read`): the gate reads their last 401. */
    keys,
    range,
    callWindow,
    /** Visible reason when `callWindow` is shorter than the range picked (null otherwise). */
    callWindowNote,
    windowNote,
    rangeKey,
    rangeSnapshot,
    restoreRange,
    /** True while `restoreRange` runs: a pager must keep its position then. */
    restoring,
    /** The picker's current choice; `custom` for a `?from&to` range. */
    rangePreset,
    setRange,
    setCustomRange,
    /** True when every signal in `needs` is present. */
    has: (needs: readonly SignalId[]) => hasSignals(capabilities.value, needs),
    /** Signals of `needs` the environment lacks, with the integration that unlocks each. */
    missing: (needs: readonly SignalId[]) =>
      missingSignals(capabilities.value, needs),
    recheck,
    refreshWhenReady,
    /** Path of a view of this environment (links). */
    pathOf: (segment: string) =>
      environmentPath(projectId, environmentId, segment),
    /** Where the API keys of the environment are managed: the Keys section of its settings. */
    keysHref: environmentKeysPath(projectId, environmentId),
  };
}
