import { useIntervalFn } from "@vueuse/core";
import { activeNavId } from "@/lib/nav";

/** How often the status line looks again (the page itself polls faster until the first data). */
const STATUS_POLL_MS = 30_000;

/**
 * Context of the app shell: where the user is (organization, project, environment), the status of
 * the environment on screen and the one active sidebar item. On organization pages the sidebar keeps
 * the last environment looked at (the cookie of `useActiveEnvironment`).
 */
export function useShell() {
  const route = useRoute();
  const { active: remembered } = useActiveEnvironment();
  const fetcher = useRequestFetch();
  const { active: organization } = useOrganizations();

  /** True on `/projects/:id/environments/:environmentId/...`: the context bar shows the environment. */
  const onEnvironment = computed(
    () =>
      typeof route.params.id === "string" &&
      typeof route.params.environmentId === "string",
  );
  const target = computed(() => {
    const { id, environmentId } = route.params;
    if (typeof id === "string" && typeof environmentId === "string")
      return { projectId: id, environmentId };
    return remembered.value;
  });
  const projectId = computed(() => target.value?.projectId ?? null);
  const environmentId = computed(() => target.value?.environmentId ?? null);

  const { data: environments } = useProjectEnvironments(projectId);
  const { data: project } = useAsyncData(
    () => `project:${projectId.value ?? "none"}`,
    async () =>
      projectId.value === null
        ? null
        : fetcher<{ id: string; name: string; slug: string }>(
            `/api/projects/${encodeURIComponent(projectId.value)}`,
          ),
    { watch: [projectId] },
  );
  const { data: projects } = useAsyncData("shell-projects", () =>
    fetcher<{ id: string; name: string; slug: string }[]>("/api/projects"),
  );
  const { data: liveStatus, refresh: refreshStatus } =
    useEnvironmentStatus(environmentId);
  if (import.meta.client) {
    useIntervalFn(() => void refreshStatus(), STATUS_POLL_MS);
  }

  const environment = computed(
    () => environments.value?.find((e) => e.id === environmentId.value) ?? null,
  );
  /** The live status of the current environment; the list row until it arrives. */
  const status = computed(
    () => liveStatus.value ?? environment.value?.status ?? null,
  );
  const now = useClientNow();

  return {
    organization,
    project,
    projects,
    environments,
    environment,
    environmentId,
    projectId,
    onEnvironment,
    status,
    now,
    activeId: computed(() => activeNavId(route.path)),
  };
}
