import { useDocumentVisibility, useIntervalFn } from "@vueuse/core";
import { toast } from "vue-sonner";
import {
  noIgnoredAttributes,
  type EnvironmentCapabilities,
  type SignalId,
} from "#shared/capabilities";
import { errorStatus, isNotFound } from "@/lib/errors";
import {
  isoBound,
  presetFrom,
  presetMs,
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

/** What the environment has received: no key traffic, a key but no span yet, or data. */
export type EnvironmentState = "empty" | "waiting" | "ready";

/**
 * Context of an environment-scoped data view (`/projects/:id/environments/:environmentId/...`):
 * route ids, the environment, its signals (P8: views say what is missing instead of showing zeros),
 * the empty / waiting state and the optional `?from=&to=` range. Throws a 404 for an environment
 * that is not in the caller's project.
 */
export async function useEnvironmentView(
  options: {
    /** Range when neither the URL nor the user's last pick says one (most views: all time). */
    defaultRange?: RangePreset;
  } = {},
) {
  const route = useRoute();
  // The effect scope of the page is lost after the first await: keep it for what must die with the page.
  const scope = getCurrentScope();
  const projectId = String(route.params.id);
  const environmentId = String(route.params.environmentId);
  const pid = encodeURIComponent(projectId);
  const eid = encodeURIComponent(environmentId);
  const activeEnvironment = useActiveEnvironment();
  // The range the user picked last, and the instant presets count back from (shared by the server
  // render and the client, so both ask for the same slice).
  const rangeCookie = useCookie<unknown>("ctxflow-range", {
    sameSite: "lax",
    maxAge: 60 * 60 * 24 * 365,
  });
  const rangeAnchor = useState("range-anchor", () => floorToMinute(Date.now()));

  // All the fetches start before the first await: Nuxt loses its context after one in a composable.
  const [
    {
      data: environments,
      error: environmentsError,
      reload: reloadEnvironments,
    },
    { data: caps, error: capsError, refresh: refreshCaps },
    { data: keys, refresh: refreshKeys },
  ] = await Promise.all([
    useProjectEnvironments(projectId),
    useFetch<EnvironmentCapabilities>(`/api/environments/${eid}/capabilities`),
    // Needs `apiKey:read`; a role without it gets no keys, which reads as "no key".
    useFetch(`/api/projects/${pid}/environments/${eid}/api-keys`, {
      default: () => [],
    }),
  ]);
  // A missing project or environment is a 404; any other failure is an error the user can retry.
  for (const failure of [environmentsError.value, capsError.value]) {
    if (failure === undefined || failure === null) continue;
    if (isNotFound(failure)) {
      throw createError({
        statusCode: 404,
        statusMessage: "Environment not found",
        fatal: true,
      });
    }
    throw createError({
      statusCode: errorStatus(failure) ?? 502,
      statusMessage: "Could not load the environment",
      fatal: true,
    });
  }
  const first = environments.value?.find((e) => e.id === environmentId);
  if (first === undefined) {
    throw createError({
      statusCode: 404,
      statusMessage: "Environment not found",
      fatal: true,
    });
  }
  if (caps.value === null || caps.value === undefined) {
    throw createError({
      statusCode: 502,
      statusMessage: "Could not load the environment signals",
      fatal: true,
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
    await Promise.all([refreshCaps(), refreshKeys()]);
  }

  // Until the first span lands the page asks again by itself, and says so when data arrives.
  // Registered in the page scope, so leaving the page stops the polling and the toast.
  if (import.meta.client) {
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
          void refreshNuxtData(environmentStatusKey(environmentId));
          toast.success("The first data has arrived.");
        }
      });
    });
  }

  /** Runs `refreshers` when the environment gets its first data: the page requests made before are stale. */
  function refreshWhenReady(...refreshers: (() => Promise<unknown>)[]): void {
    watch(state, (now, before) => {
      if (now === "ready" && before !== "ready") {
        void Promise.all(refreshers.map((r) => r()));
      }
    });
  }

  /** `?from=&to=` of the URL when valid and not empty (a drill-down or hand-made range). */
  const explicit = computed(() => {
    const from = isoBound(
      typeof route.query.from === "string" ? route.query.from : undefined,
    );
    const to = isoBound(
      typeof route.query.to === "string" ? route.query.to : undefined,
    );
    // An invalid bound, or a range that is empty, is ignored: the API would answer 400.
    return from !== undefined &&
      to !== undefined &&
      Date.parse(from) >= Date.parse(to)
      ? { from: undefined, to: undefined }
      : { from, to };
  });
  /**
   * The range picker: `?from&to` win (`custom`), else `?range=`, else the one the user picked last
   * (cookie), else the page default.
   */
  const rangePreset = computed<RangePreset | "custom">(() => {
    const e = explicit.value;
    if (e.from !== undefined || e.to !== undefined) return "custom";
    return (
      rangePresetOf(route.query.range) ??
      rangePresetOf(rangeCookie.value) ??
      options.defaultRange ??
      "all"
    );
  });
  /** Optional `from` / `to` of the page, ISO 8601, passed to the API as the slice. */
  const range = computed(() => {
    const preset = rangePreset.value;
    return preset === "custom"
      ? explicit.value
      : { from: presetFrom(preset, rangeAnchor.value), to: undefined };
  });

  /** Picks a preset: remembered for the next visits and written in the URL (cursors reset). */
  async function setRange(preset: RangePreset): Promise<void> {
    rangeCookie.value = preset;
    rangeAnchor.value = floorToMinute(Date.now());
    const query = Object.fromEntries(
      Object.entries(route.query).filter(
        ([key]) =>
          key !== "from" &&
          key !== "to" &&
          key !== "cursor" &&
          !key.endsWith("_trail") &&
          !key.endsWith("cursor"),
      ),
    );
    await navigateTo({ query: { ...query, range: preset } });
  }

  /**
   * The range as the `from` and `to` the call views require (D18): both bounds, at most 30 days
   * apart. A preset ends now; all time, and a custom range that is longer, keep the last 30 days
   * before their end.
   */
  const callWindow = computed(() => {
    const preset = rangePreset.value;
    const custom = preset === "custom" ? explicit.value : null;
    const to = custom?.to ?? new Date(rangeAnchor.value).toISOString();
    const ms = Math.min(
      preset === "custom" ? MAX_WINDOW_MS : (presetMs(preset) ?? MAX_WINDOW_MS),
      MAX_WINDOW_MS,
    );
    const floor = new Date(Date.parse(to) - ms).toISOString();
    const from =
      custom?.from !== undefined && Date.parse(custom.from) > Date.parse(floor)
        ? custom.from
        : floor;
    return { from, to };
  });

  /**
   * Says it when `callWindow` cut the range the user asked for (D18): all time, or a custom range
   * longer than 30 days (an open end counts as longer). Null when the window is the range.
   */
  const callWindowNote = computed<string | null>(() => {
    const preset = rangePreset.value;
    if (preset === "all") {
      return "All time shows the last 30 days: the call views keep a window of 30 days at most.";
    }
    if (preset !== "custom") return null;
    const { from, to } = explicit.value;
    const end = to === undefined ? rangeAnchor.value : Date.parse(to);
    return from === undefined || end - Date.parse(from) > MAX_WINDOW_MS
      ? "This range is longer than 30 days: the call views show the last 30 days of it."
      : null;
  });

  /** The range as a string: watch this, not `range` (a new object on every query change, cursors included). */
  const rangeKey = computed(
    () => `${range.value.from ?? ""}|${range.value.to ?? ""}`,
  );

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
    /** The picker's current choice; `custom` for a `?from&to` range. */
    rangePreset,
    setRange,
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
