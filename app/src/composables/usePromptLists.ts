import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useCursorList } from "@/composables/useCursorList";
import {
  getPromptQueryKey,
  listPromptsOptions,
  listPromptRolloutsInfiniteQueryKey,
  listPromptsQueryKey,
  listPromptVersionsInfiniteQueryKey,
} from "@/generated/api/@tanstack/vue-query.gen";
import {
  listPromptRollouts,
  listPromptVersions,
} from "@/generated/api/sdk.gen";

/** Every prompt of a project, archived ones included: conversations of the past may have used them. */
export function useProjectPrompts(projectId: string) {
  return useQuery(
    listPromptsOptions({
      path: { projectId },
      query: { includeArchived: true },
    }),
  );
}

/** The versions of a prompt, newest first. */
export function usePromptVersions(
  path: { projectId: string; promptId: string },
  limit: number,
) {
  return useCursorList(
    listPromptVersionsInfiniteQueryKey({ path, query: { limit } }),
    async (at, signal) =>
      (
        await listPromptVersions({
          path,
          query: { ...at, limit },
          signal,
          throwOnError: true,
        })
      ).data,
  );
}

const ROLLOUT_PAGE = 20;

/** The publications of a prompt in one environment, newest first: the first one is live. */
export function usePromptRollouts(path: {
  projectId: string;
  environmentId: string;
  promptId: string;
}) {
  return useCursorList(
    listPromptRolloutsInfiniteQueryKey({
      path,
      query: { limit: ROLLOUT_PAGE },
    }),
    async (at, signal) =>
      (
        await listPromptRollouts({
          path,
          query: { ...at, limit: ROLLOUT_PAGE },
          signal,
          throwOnError: true,
        })
      ).data,
  );
}

/** Reads again what a change to a prompt can have moved: the list, the prompt, its versions and publications. */
export function useRereadPrompts(projectId: string) {
  const client = useQueryClient();
  return async (promptId: string, environmentId: string): Promise<void> => {
    const path = { projectId, promptId };
    await Promise.all(
      [
        listPromptsQueryKey({ path: { projectId } }),
        getPromptQueryKey({ path }),
        listPromptVersionsInfiniteQueryKey({ path }),
        listPromptRolloutsInfiniteQueryKey({
          path: { ...path, environmentId },
        }),
      ].map((queryKey) => client.invalidateQueries({ queryKey })),
    );
  };
}
