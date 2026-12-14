import { useQuery } from "@tanstack/vue-query";
import { computed, toValue, type MaybeRefOrGetter } from "vue";
import { orpc } from "@/lib/orpc";

/**
 * Environments of a project with their ingest status. The shell, the environment views and the
 * project page read the same query, so one request serves them and a refresh reaches all. A null
 * project id makes no request.
 */
export function useProjectEnvironments(
  projectId: MaybeRefOrGetter<string | null>,
) {
  const query = useQuery(
    computed(() => {
      const id = toValue(projectId);
      return {
        ...orpc.projectEnvironments.environments.list.queryOptions({
          input: { projectId: id ?? "" },
        }),
        enabled: id !== null,
      };
    }),
  );
  return {
    data: computed(() =>
      toValue(projectId) === null ? null : (query.data.value ?? null),
    ),
    error: query.error,
    pending: query.isPending,
    refresh: () => query.refetch(),
    /** Reads the environments again and updates every reader (after creating or deleting one). */
    reload: async (): Promise<void> => {
      await query.refetch();
    },
  };
}
