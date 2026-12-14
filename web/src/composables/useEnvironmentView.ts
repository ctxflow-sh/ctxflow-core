import { ORPCError } from "@orpc/client";
import { useQuery } from "@tanstack/vue-query";
import { useDocumentVisibility, useIntervalFn } from "@vueuse/core";
import { toast } from "vue-sonner";
import { computed, getCurrentScope, nextTick, ref, watch, type Ref } from "vue";
import { useRoute, useRouter, type LocationQuery } from "vue-router";
import {
  noIgnoredAttributes,
  type EnvironmentCapabilities,
  type SignalId,
} from "#shared/capabilities";
import { useActiveEnvironment } from "@/composables/useActiveEnvironment";
import { useEnvironmentStatus } from "@/composables/useEnvironmentStatus";
import { useProjectEnvironments } from "@/composables/useProjectEnvironments";
import { readCookie, writeCookie } from "@/lib/cookie";
import { errorStatus, isNotFound } from "@/lib/errors";
import { orpc } from "@/lib/orpc";
import {
  DEFAULT_RANGE_PRESET,
  fromDateInput,
  isoBound,
  presetFrom,
  rangePresetOf,
  type RangePreset,
} from "@/lib/range";
import { MAX_WINDOW_MS } from "#shared/call-operations";
import { environmentPath } from "@/lib/nav";
import { hasSignals, missingSignals } from "@/lib/signals";

/** `ms` rounded down to the minute. */
const floorToMinute = (ms: number): number => ms - (ms % 60_000);

/** How often an environment without data looks for its first spans. */
const POLL_MS = 5000;

/** The cookie that keeps the range the user picked last, and for how long. */
const RANGE_COOKIE = "ctxflow-range";
const RANGE_COOKIE_MAX_AGE = 60 * 60 * 24 * 365;

/** A range as the user left it: what `restoreRange` puts back. */
export interface RangeSnapshot {
  query: LocationQuery;
  anchor: number;
  cookie: unknown;
}

/** Resolves once `pending` is false (at once when it already is). */
function untilLoaded(pending: Ref<boolean>): Promise<void> {
  if (!pending.value) return Promise.resolve();
  return new Promise((resolve) => {
    const stop = watch(
      pending,
      (now) => {
        if (now) return;
        stop();
        resolve();
      },
      { flush: "sync" },
    );
  });
}

/** What the environment has received: no key traffic, a key but no span yet, or data. */
export type EnvironmentState = "empty" | "waiting" | "ready";

/**
 * Context of an environment-scoped data view (`/projects/:id/environments/:environmentId/...`):
 * route ids, the environment, its signals (views say what is missing instead of showing zeros),
 * the empty / waiting state and the range (`?range=`, or `?from=&to=`). Throws a 404 for an environment
 * that is not in the caller's project.
 */
export async function useEnvironmentView() {
  const route = useRoute();
  const router = useRouter();
  // The effect scope of the page is lost after the first await: keep it for what must die with the page.
  const scope = getCurrentScope();
  const projectId = String(route.params.id);
  const environmentId = String(route.params.environmentId);
  const activeEnvironment = useActiveEnvironment();
  // The range the user picked last, and the instant presets count back from. Each instance keeps
  // its own anchor: a navigation reads up to now, and the page it leaves, which stays mounted until
  // the new one is ready, never sees its range change.
  const rangeCookie = ref<unknown>(readCookie(RANGE_COOKIE));
  /** Remembers the preset (or puts a stored value back). */
  const setRangeCookie = (value: unknown): void => {
    rangeCookie.value = value;
    writeCookie(RANGE_COOKIE, value, RANGE_COOKIE_MAX_AGE);
  };
  const rangeAnchor = ref(floorToMinute(Date.now()));

  // All the reads start before the first await: the instance of the page is lost after one.
  const {
    data: environments,
    error: environmentsError,
    pending: environmentsPending,
    reload: reloadEnvironments,
  } = useProjectEnvironments(projectId);
  const capsQuery = useQuery(
    orpc.envReads.capabilities.queryOptions({ input: { environmentId } }),
  );
  // Needs `apiKey:read`; a role without it gets no keys, which reads as "no key".
  const keysQuery = useQuery(
    orpc.projectEnvironments.apiKeys.list.queryOptions({
      input: { projectId, environmentId },
    }),
  );
  const keys = computed(() => keysQuery.data.value ?? []);
  const currentStatus = useEnvironmentStatus(
    environmentId,
    () =>
      environments.value?.find((e) => e.id === environmentId)?.status ?? null,
  );
  await Promise.all([
    untilLoaded(environmentsPending),
    untilLoaded(capsQuery.isPending),
    untilLoaded(keysQuery.isPending),
  ]);
  const notFound = () =>
    new ORPCError("NOT_FOUND", {
      status: 404,
      message: "Environment not found",
    });
  // A missing project or environment is a 404; any other failure is an error the user can retry.
  for (const failure of [environmentsError.value, capsQuery.error.value]) {
    if (failure === undefined || failure === null) continue;
    if (isNotFound(failure)) throw notFound();
    throw new ORPCError("BAD_GATEWAY", {
      status: errorStatus(failure) ?? 502,
      message: "Could not load the environment",
    });
  }
  const first = environments.value?.find((e) => e.id === environmentId);
  if (first === undefined) throw notFound();
  const caps = capsQuery.data;
  if (caps.value === undefined) {
    throw new ORPCError("BAD_GATEWAY", {
      status: 502,
      message: "Could not load the environment signals",
    });
  }
  activeEnvironment.set({ projectId, environmentId });
  // Follows the shared environments key, so a rename (or any refresh) reaches the views at once.
  const current = computed(
    () => environments.value?.find((e) => e.id === environmentId) ?? first,
  );

  const capabilities = computed<EnvironmentCapabilities>(
    () =>
      caps.value ?? {
        environmentId,
        signals: [],
        derived: [],
        ignoredAttributes: noIgnoredAttributes(),
      },
  );
  const state = computed<EnvironmentState>(() => {
    if (capabilities.value.signals.some((s) => s.present)) return "ready";
    return keys.value.some((k) => k.revokedAt === null) ? "waiting" : "empty";
  });

  /** Reloads the signals and the keys: the "check again" action. The status line has its own poller (the shell). */
  async function recheck(): Promise<void> {
    await Promise.all([capsQuery.refetch(), keysQuery.refetch()]);
  }

  // Until the first span lands the page asks again by itself, and says so when data arrives.
  // Registered in the page scope, so leaving the page stops the polling and the toast.
  scope?.run(() => {
    const poll = useIntervalFn(() => void recheck(), POLL_MS, {
      immediate: false,
    });
    const visibility = useDocumentVisibility();
    /** Polls only while there is no data and the tab is visible. */
    const sync = (): void => {
      if (state.value !== "ready" && visibility.value === "visible")
        poll.resume();
      else poll.pause();
    };
    sync();
    watch(visibility, sync);
    watch(state, (now, before) => {
      sync();
      if (now === "ready" && before !== "ready") {
        // The status line moves on with the data without waiting for its own poll.
        void currentStatus.refresh();
        toast.success("The first data has arrived.");
      }
    });
  });

  /** Runs `refreshers` when the environment gets its first data: the page requests made before are stale. */
  function refreshWhenReady(...refreshers: (() => Promise<unknown>)[]): void {
    watch(state, (now, before) => {
      if (now === "ready" && before !== "ready") {
        // The first data is newer than the range the page asked for: move its end to now. That
        // refetches every read whose query follows the range; when the range did not move (a
        // custom one), the refreshers do it.
        const keyBefore = rangeKey.value;
        rangeAnchor.value = floorToMinute(Date.now());
        if (rangeKey.value === keyBefore) {
          void Promise.all(refreshers.map((r) => r()));
        }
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

  /** Picks a preset: remembered for the next visits and written in the URL (cursors reset). */
  async function setRange(preset: RangePreset): Promise<void> {
    setRangeCookie(preset);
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
      setRangeCookie(snapshot.cookie);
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

  /** Says it when `callWindow` cut the range the user asked for (longer than 30 days); null otherwise. */
  const callWindowNote = computed<string | null>(() => {
    const { from, to } = range.value;
    return Date.parse(to) - Date.parse(from) > MAX_WINDOW_MS
      ? "This range is longer than 30 days: the call views show the last 30 days of it."
      : null;
  });

  /** The range as a string: watch this, not `range` (a new object on every query change, cursors included). */
  const rangeKey = computed(() => `${range.value.from}|${range.value.to}`);

  return {
    projectId,
    environmentId,
    /** The environment row, always the latest one of the shared environments key. */
    get environment() {
      return current.value;
    },
    /** Current name of the environment (changes after a rename). */
    get environmentName(): string {
      return current.value.name;
    },
    /** Reads the project's environments again into the shared key (after a rename). */
    reloadEnvironments,
    caps: capabilities,
    state,
    /** API keys of the environment (empty without `apiKey:read`): the gate reads their last 401. */
    keys,
    range,
    callWindow,
    /** Visible reason when `callWindow` is shorter than the range picked (null otherwise). */
    callWindowNote,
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
    /** Where the API keys of the environment are managed: its Keys view. */
    keysHref: environmentPath(projectId, environmentId, "keys"),
  };
}
