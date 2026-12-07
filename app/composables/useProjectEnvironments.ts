import type { EnvironmentRow } from "#shared/environment-status";

/** Key of the environments of a project in the Nuxt data cache: refresh it after creating one. */
const projectEnvironmentsKey = (projectId: string | null): string =>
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
  const asyncData = useAsyncData(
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
  /**
   * Reads the environments of this caller's project and writes them to the shared key. Use it
   * instead of `refresh()`: that runs the handler of the first caller, which may be the shell, and
   * the shell may have no project (after a delete cleared the remembered environment). The
   * `refresh` returned with it has that same limit.
   */
  async function reload(): Promise<void> {
    const id = toValue(projectId);
    if (id === null) return;
    asyncData.data.value = await fetcher<EnvironmentRow[]>(
      `/api/projects/${encodeURIComponent(id)}/environments`,
    );
  }
  const { data, error, status, pending, refresh, execute, clear } = asyncData;
  const result = {
    data,
    error,
    status,
    pending,
    refresh,
    execute,
    clear,
    reload,
  };
  // Awaitable like `useAsyncData`: the pages `await` it and read the same fields.
  return Object.assign(
    asyncData.then(() => result),
    result,
  );
}
