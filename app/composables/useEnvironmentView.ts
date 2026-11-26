import { useDocumentVisibility, useIntervalFn } from "@vueuse/core";
import { toast } from "vue-sonner";
import {
  noIgnoredAttributes,
  type EnvironmentCapabilities,
  type SignalId,
} from "#shared/capabilities";
import { errorStatus, isNotFound } from "@/lib/errors";
import { isoBound } from "@/lib/range";
import { environmentPath } from "@/lib/nav";
import { hasSignals, missingSignals } from "@/lib/signals";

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
export async function useEnvironmentView() {
  const route = useRoute();
  // The effect scope of the page is lost after the first await: keep it for what must die with the page.
  const scope = getCurrentScope();
  const projectId = String(route.params.id);
  const environmentId = String(route.params.environmentId);
  const pid = encodeURIComponent(projectId);
  const eid = encodeURIComponent(environmentId);
  const activeEnvironment = useActiveEnvironment();

  // All the fetches start before the first await: Nuxt loses its context after one in a composable.
  const [
    { data: environments, error: environmentsError },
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
  const environment = environments.value?.find((e) => e.id === environmentId);
  if (environment === undefined) {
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

  const capabilities = computed<EnvironmentCapabilities>(
    () =>
      caps.value ?? {
        environmentId,
        signals: [],
        custodyMode: null,
        custodyKeys: [],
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

  /** Optional `?from=&to=` of the page, ISO 8601, passed to the API as the slice. */
  const range = computed(() => {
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
  /** The range as a string: watch this, not `range` (a new object on every query change, cursors included). */
  const rangeKey = computed(
    () => `${range.value.from ?? ""}|${range.value.to ?? ""}`,
  );

  return {
    projectId,
    environmentId,
    environment,
    environmentName: environment.name,
    caps: capabilities,
    state,
    /** API keys of the environment (empty without `apiKey:read`): the gate reads their last 401. */
    keys,
    range,
    rangeKey,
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
