import type { EnvironmentRow } from "#shared/environment-status";

/**
 * Environments of a project with their ingest status. The shell and the environment views read
 * the same key, so one request serves both. A null project id makes no request.
 */
export function useProjectEnvironments(
  projectId: MaybeRefOrGetter<string | null>,
) {
  const fetcher = useRequestFetch();
  return useAsyncData(
    () => `environments:${toValue(projectId) ?? "none"}`,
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
