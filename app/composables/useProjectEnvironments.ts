import type { EnvironmentRow } from "#shared/environment-status";

/** Key of the environments of a project in the Nuxt data cache: refresh it after creating one. */
export const projectEnvironmentsKey = (projectId: string | null): string =>
  `environments:${projectId ?? "none"}`;

/**
 * Environments of a project with their ingest status. The shell, the environment views and the
 * project page read the same key, so one request serves them and a refresh reaches all. A null
 * project id makes no request.
 */
export function useProjectEnvironments(
  projectId: MaybeRefOrGetter<string | null>,
) {
  const fetcher = useRequestFetch();
  return useAsyncData(
    () => projectEnvironmentsKey(toValue(projectId)),
    async () => {
      const id = toValue(projectId);
      return id === null
        ? null
        : fetcher<EnvironmentRow[]>(
            `/api/projects/${encodeURIComponent(id)}/environments`,
          );
    },
    { watch: [() => toValue(projectId)] },
  );
}
