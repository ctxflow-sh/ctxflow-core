import type { EnvironmentStatus } from "#shared/environment-status";

/** Key of the status of one environment in the Nuxt data cache. */
export const environmentStatusKey = (environmentId: string): string =>
  `environment-status:${environmentId}`;

/**
 * Ingest status of an environment (`GET /api/environments/:id/status`). The shell and the views
 * read the same key, so one request serves both. A null id makes no request.
 */
export function useEnvironmentStatus(
  environmentId: MaybeRefOrGetter<string | null>,
) {
  const fetcher = useRequestFetch();
  return useAsyncData<EnvironmentStatus | null>(
    () => environmentStatusKey(toValue(environmentId) ?? "none"),
    async () => {
      const id = toValue(environmentId);
      return id === null
        ? null
        : fetcher<EnvironmentStatus>(
            `/api/environments/${encodeURIComponent(id)}/status`,
          );
    },
    { watch: [() => toValue(environmentId)] },
  );
}
