import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed } from "vue";
import { useRouter } from "vue-router";
import { toast } from "vue-sonner";
import { errorMessage } from "@/lib/errors";
import { environmentPath } from "@/lib/nav";
import { orpc } from "@/lib/orpc";

/** Slug of the project that holds the demo agent. */
const DEMO_PROJECT_SLUG = "demo-agent";

/** Slug of the environment of the demo project that receives the traces. */
const DEMO_ENVIRONMENT_SLUG = "development";

/** True when `slug` is the demo agent project. */
export function isDemoProject(slug: string): boolean {
  return slug === DEMO_PROJECT_SLUG;
}

/** Whether the instance has a demo agent (`enabled`) and it can chat (`chat`). */
export function useDemoAgentStatus() {
  return useQuery({
    ...orpc.instance.demoAgent.get.queryOptions(),
    staleTime: 60_000,
  });
}

/** The live `demo-agent` project of the active organization (the shell's projects query), or undefined. */
export function useDemoProject() {
  const projects = useQuery(orpc.projects.list.queryOptions());
  return {
    query: projects,
    project: computed(() =>
      projects.data.value?.find((p) => isDemoProject(p.slug)),
    ),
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
  const mutation = useMutation(orpc.demoAgent.create.mutationOptions());

  async function create(): Promise<void> {
    if (mutation.isPending.value) return;
    try {
      const { project } = await mutation.mutateAsync({});
      await queryClient.invalidateQueries({
        queryKey: orpc.projects.list.key(),
      });
      if (status.data.value?.chat === true) {
        await router.push("/demo");
        return;
      }
      const environments =
        await orpc.projectEnvironments.environments.list.call({
          projectId: project.id,
        });
      const development = environments.find(
        (e) => e.slug === DEMO_ENVIRONMENT_SLUG,
      );
      await router.push(
        development === undefined
          ? `/projects/${encodeURIComponent(project.id)}`
          : environmentPath(project.id, development.id),
      );
    } catch (error) {
      toast.error(errorMessage(error, "Could not create the demo."));
      await queryClient.invalidateQueries({
        queryKey: orpc.projects.list.key(),
      });
    }
  }

  return { create, pending: mutation.isPending };
}
