import { z } from "zod";
import type { EnvironmentCapabilities, SignalId } from "#shared/capabilities";
import type { MissingSignal } from "@/components/views/UnavailableBanner.vue";
import { SIGNAL_CATALOG } from "#shared/capabilities";

/** What the environment has received: no key traffic, a key but no span yet, or data. */
export type GateState = "empty" | "waiting" | "ready";

/**
 * Context of an environment-scoped data view: the route ids, the project and environment names,
 * the signals the environment has (P8: views say what is missing instead of showing zeros) and
 * the empty / waiting gate. Throws a 404 for a project or environment that is not the caller's.
 */
export async function useEnvironmentView() {
  const route = useRoute();
  const projectId = String(route.params.projectId);
  const environmentId = String(route.params.environmentId);
  if (!z.uuid().safeParse(projectId).success) {
    throw createError({
      statusCode: 404,
      statusMessage: "Project not found",
      fatal: true,
    });
  }
  const pid = encodeURIComponent(projectId);
  const eid = encodeURIComponent(environmentId);

  // All the fetches start before the first await: Nuxt loses its context after one in a composable.
  const [
    { data: project },
    { data: environments, error },
    { data: caps, refresh: refreshCaps },
    { data: keys, refresh: refreshKeys },
  ] = await Promise.all([
    useFetch(`/api/projects/${pid}`),
    useFetch(`/api/projects/${pid}/environments`),
    useFetch<EnvironmentCapabilities>(`/api/environments/${eid}/capabilities`),
    useFetch(`/api/projects/${pid}/environments/${eid}/api-keys`, {
      default: () => [],
    }),
  ]);
  const environment = environments.value?.find((e) => e.id === environmentId);
  if (error.value || !environment) {
    throw createError({
      statusCode: 404,
      statusMessage: "Environment not found",
      fatal: true,
    });
  }
  if (caps.value === null) {
    throw createError({
      statusCode: 502,
      statusMessage: "Could not load the environment signals",
      fatal: true,
    });
  }
  const capabilities = computed<EnvironmentCapabilities>(
    () => caps.value ?? { environmentId, signals: [] },
  );
  const noSignal = computed(
    () => !capabilities.value.signals.some((s) => s.present),
  );
  const gate = computed<GateState>(() => {
    if (!noSignal.value) return "ready";
    return keys.value.some((k) => k.revokedAt === null) ? "waiting" : "empty";
  });

  /** Signals of `needs` the environment lacks, with the integration that unlocks each. */
  function missing(needs: readonly SignalId[]): MissingSignal[] {
    const present = new Set(
      capabilities.value.signals.filter((s) => s.present).map((s) => s.signal),
    );
    return needs
      .filter((s) => !present.has(s))
      .map((signal) => ({
        signal,
        name: SIGNAL_CATALOG[signal].name,
        unlockedBy: SIGNAL_CATALOG[signal].unlockedBy,
      }));
  }

  /** Reloads the signals (and the keys while nothing has arrived): the "check again" action. */
  async function recheck(): Promise<void> {
    await Promise.all([refreshCaps(), refreshKeys()]);
  }

  /** Optional `?from=&to=` of the page, ISO 8601, passed to the API as the slice. */
  const range = computed(() => ({
    from: typeof route.query.from === "string" ? route.query.from : undefined,
    to: typeof route.query.to === "string" ? route.query.to : undefined,
  }));

  const base = `/projects/${pid}/environments/${eid}`;
  return {
    projectId,
    environmentId,
    projectName: computed(() => project.value?.name ?? "Project"),
    environmentName: environment.name,
    caps: capabilities,
    gate,
    missing,
    recheck,
    range,
    /** Route prefix of this environment's views, for links. */
    base,
    keysHref: `/projects/${pid}`,
  };
}
