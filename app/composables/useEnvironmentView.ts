import type { EnvironmentCapabilities } from "#shared/capabilities";
import { environmentPath } from "@/lib/nav";
import { hasSignals } from "@/lib/signals";

/** Where an environment is in its life: no key or traffic, key but no data, or showing data. */
export type EnvironmentState = "empty" | "waiting" | "ready";

/**
 * Context of an environment-scoped view (`/projects/:id/environments/:environmentId/...`): the
 * route ids, the environment, its capabilities (P8) and the state derived from them. Runs in
 * `<script setup>` of a page (awaits the environment and the capabilities). Throws 404 when the
 * environment is not found in the project.
 */
export async function useEnvironmentView() {
  const route = useRoute();
  const projectId = String(route.params.id);
  const environmentId = String(route.params.environmentId);
  const requestFetch = useRequestFetch();
  const activeEnvironment = useActiveEnvironment();
  const eid = encodeURIComponent(environmentId);
  const pid = encodeURIComponent(projectId);

  // Every composable starts before the first `await`: Nuxt loses its context after it.
  const environmentsRequest = useFetch(`/api/projects/${pid}/environments`);
  const capsRequest = useFetch<EnvironmentCapabilities>(
    `/api/environments/${eid}/capabilities`,
  );
  /** Any key still usable, asked only while no signal has arrived (needs `apiKey:read`; a role without it counts as none). */
  const hasKeyRequest = useAsyncData(
    `env-has-key-${environmentId}`,
    async () => {
      const { data: found } = await capsRequest;
      if (found.value?.signals.some((s) => s.present) ?? false) return false;
      try {
        const keys = await requestFetch(
          `/api/projects/${pid}/environments/${eid}/api-keys`,
        );
        return keys.some((k) => k.revokedAt === null);
      } catch {
        return false;
      }
    },
  );
  const [
    { data: environments },
    { data: caps, refresh: refreshCaps },
    { data: hasKey, refresh: refreshKeys },
  ] = await Promise.all([environmentsRequest, capsRequest, hasKeyRequest]);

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
      statusMessage: "Could not read the environment capabilities",
      fatal: true,
    });
  }
  activeEnvironment.set({ projectId, environmentId });

  const state = computed<EnvironmentState>(() => {
    if (caps.value && caps.value.signals.some((s) => s.present)) return "ready";
    return hasKey.value === true ? "waiting" : "empty";
  });

  /** Reloads what decides the state (the "Check again" of the waiting state). */
  async function recheck(): Promise<void> {
    await refreshCaps();
    await refreshKeys();
  }

  return {
    projectId,
    environmentId,
    environment,
    caps: computed<EnvironmentCapabilities>(
      () => caps.value ?? { environmentId, signals: [] },
    ),
    state,
    /** Project page, where the API keys are created. */
    keysHref: `/projects/${encodeURIComponent(projectId)}`,
    /** Path of a view of this environment. */
    pathOf: (segment: string) =>
      environmentPath(projectId, environmentId, segment),
    has: (...needs: Parameters<typeof hasSignals>[1]) =>
      caps.value ? hasSignals(caps.value, needs) : false,
    recheck,
  };
}
