import type { EnvironmentStatus } from "#shared/environment-status";

/** Key of the status of one environment in the Nuxt data cache. */
export const environmentStatusKey = (environmentId: string): string =>
  `environment-status:${environmentId}`;

/**
 * Ingest status of an environment. It starts from `seed` (the environment's row of the project
 * list, which already carries its status), so no request is made on load; `refresh` asks
 * `GET /api/environments/:id/status` and the answer replaces the seed. The shell and the views
 * share one key. A null id makes no request.
 */
export function useEnvironmentStatus(
  environmentId: MaybeRefOrGetter<string | null>,
  seed: MaybeRefOrGetter<EnvironmentStatus | null>,
) {
  const fetcher = useRequestFetch();
  const { data, refresh } = useAsyncData<EnvironmentStatus | null>(
    () => environmentStatusKey(toValue(environmentId) ?? "none"),
    async () => {
      const id = toValue(environmentId);
      return id === null
        ? null
        : fetcher<EnvironmentStatus>(
            `/api/environments/${encodeURIComponent(id)}/status`,
          );
    },
    { watch: [() => toValue(environmentId)], immediate: false },
  );
  /** The live answer once there is one, else the seed. */
  const status = computed(() => data.value ?? toValue(seed));
  return { status, refresh };
}
