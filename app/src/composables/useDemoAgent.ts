import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed } from "vue";
import { useRouter } from "vue-router";
import { toast } from "vue-sonner";
import { errorMessage } from "@/lib/errors";
import { environmentPath } from "@/lib/nav";
import type { ProjectKind } from "#shared/project-kind";
import {
  createDemoAgentProjectMutation,
  getDemoAgentStatusOptions,
  listProjectsOptions,
  listProjectsQueryKey,
} from "@/generated/api/@tanstack/vue-query.gen";

/** True when the project is the demo agent project. */
export function isDemoProject(project: { kind: ProjectKind }): boolean {
  return project.kind === "demo";
}

/** Whether the instance has a demo agent (`enabled`) and it can chat (`chat`). */
export function useDemoAgentStatus() {
  return useQuery({
    ...getDemoAgentStatusOptions(),
    staleTime: 60_000,
  });
}

/** The live demo project (kind `demo`) of the active organization (the shell's projects query), or undefined. */
export function useDemoProject() {
  const projects = useQuery(listProjectsOptions());
  return {
    query: projects,
    project: computed(() => projects.data.value?.find((p) => isDemoProject(p))),
  };
}

/**
 * Creates the demo agent project, reads the projects again and opens the chat demo, or the
 * Development environment of the project when the service cannot chat. Errors go to a toast.
 */
export function useCreateDemoAgent() {
  const router = useRouter();
  const queryClient = useQueryClient();
  const status = useDemoAgentStatus();
  const mutation = useMutation(createDemoAgentProjectMutation());

  async function create(): Promise<void> {
    if (mutation.isPending.value) return;
    try {
      const { project, environmentId } = await mutation.mutateAsync({});
      await queryClient.invalidateQueries({
        queryKey: listProjectsQueryKey(),
      });
      if (status.data.value?.chat === true) {
        await router.push("/demo");
        return;
      }
      await router.push(environmentPath(project.id, environmentId));
    } catch (error) {
      toast.error(errorMessage(error, "Could not create the demo."));
      await queryClient.invalidateQueries({
        queryKey: listProjectsQueryKey(),
      });
    }
  }

  return { create, pending: mutation.isPending };
}
