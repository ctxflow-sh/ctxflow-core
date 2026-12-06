import { useDocumentVisibility, useIntervalFn, useMounted } from "@vueuse/core";
import { activeNavId } from "@/lib/nav";

/** Name of the state a page sets to mark another sidebar item than its route says (the turn of a step). */
const NAV_OVERRIDE_STATE = "nav-override";

/** The sidebar item a page marks instead of the one of its route, and the path of the page that set it. */
interface NavOverride {
  id: string;
  path: string;
}

/** The override of the page on screen; its path keeps a leaving page from marking the next one. */
export function useNavOverride() {
  return useState<NavOverride | null>(NAV_OVERRIDE_STATE, () => null);
}

/** How often the status line looks again (the page itself polls faster until the first data). */
const STATUS_POLL_MS = 30_000;

/** Key of the project list of the switcher: refresh it after creating a project. */
export const SHELL_PROJECTS_KEY = "shell-projects";

/**
 * The projects of the active organization (switcher, sidebar fallback). The layout awaits it before
 * `useShell`, so the server knows the fallback project and renders the sidebar complete.
 */
export function useShellProjects() {
  const fetcher = useRequestFetch();
  return useAsyncData(SHELL_PROJECTS_KEY, () =>
    fetcher<{ id: string; name: string; slug: string }[]>("/api/projects"),
  );
}

/**
 * Context of the app shell: where the user is (organization, project, environment), the status of
 * the environment on screen and the one active sidebar item. Without an environment in the route the
 * sidebar uses the last environment looked at (the cookie of `useActiveEnvironment`) when it is in
 * a project the caller sees, else the first environment of the project shown (the route's project,
 * else the first project).
 */
export function useShell() {
  const route = useRoute();
  const { active: remembered } = useActiveEnvironment();
  const fetcher = useRequestFetch();
  const { active: organization, activeId: activeOrganizationId } =
    useOrganizations();

  /** True on `/projects/:id/environments/:environmentId/...`: the context bar shows the environment. */
  const onEnvironment = computed(
    () =>
      typeof route.params.id === "string" &&
      typeof route.params.environmentId === "string",
  );
  /** Project named by the route (`/projects/:id...`); null on the organization and account pages. */
  const routeProjectId = computed(() =>
    typeof route.params.id === "string" ? route.params.id : null,
  );
  const { data: projects } = useShellProjects();
  // The organization the loaded list belongs to (the session knows it on the server too; `organization` comes from a list that can fail or lag): after a switch the old list stays until the new one lands and must not be used.
  const listOrganization = ref<string | null>(null);
  watch(
    projects,
    () => {
      listOrganization.value = activeOrganizationId.value ?? null;
    },
    { immediate: true, flush: "sync" },
  );
  /** Projects of the active organization; null while they are not loaded, after a failure or while a switch is pending. */
  const visibleProjects = computed(() =>
    listOrganization.value === (activeOrganizationId.value ?? null)
      ? (projects.value ?? null)
      : null,
  );
  /**
   * The project of the sidebar: the route's, else the remembered one when it is in the loaded
   * projects, else the first of them. Null without a loaded list (an error, or an organization
   * switch in progress) and when the caller has no project: no request goes to a project that is
   * not known to be the caller's.
   */
  const projectId = computed<string | null>(() => {
    if (routeProjectId.value !== null) return routeProjectId.value;
    const list = visibleProjects.value;
    if (list === null) return null;
    const rememberedProject = remembered.value?.projectId;
    if (list.some((p) => p.id === rememberedProject))
      return rememberedProject ?? null;
    return list[0]?.id ?? null;
  });
  const { data: environments, refresh: refreshEnvironments } =
    useProjectEnvironments(projectId);
  /**
   * The environment of the sidebar: the route's, else the remembered one when it is in the
   * environments of the project shown, else the first of them (null until they load).
   */
  const environmentId = computed<string | null>(() => {
    const { id, environmentId: routeEnvironment } = route.params;
    if (typeof id === "string" && typeof routeEnvironment === "string")
      return routeEnvironment;
    const list = environments.value;
    const rememberedEnvironment =
      remembered.value?.projectId === projectId.value
        ? remembered.value?.environmentId
        : undefined;
    if (list === null || list === undefined) return null;
    if (list.some((e) => e.id === rememberedEnvironment))
      return rememberedEnvironment ?? null;
    return list[0]?.id ?? null;
  });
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
  const environment = computed(
    () => environments.value?.find((e) => e.id === environmentId.value) ?? null,
  );
  /** The live status of the current environment; the list row until the first poll. */
  const { status, refresh: refreshStatus } = useEnvironmentStatus(
    environmentId,
    () => environment.value?.status ?? null,
  );
  // Poll while the tab is visible; coming back to it refreshes at once.
  if (import.meta.client) {
    const visibility = useDocumentVisibility();
    const poll = useIntervalFn(() => void refreshStatus(), STATUS_POLL_MS);
    watch(visibility, (now) => {
      if (now === "visible") {
        void refreshStatus();
        poll.resume();
      } else {
        poll.pause();
      }
    });
  }
  const now = useClientNow();
  const navOverride = useNavOverride();
  // A page sets the override while it renders, after the shell: the server paints the route's own item and the override applies once mounted, so both renders agree.
  const mounted = useMounted();

  return {
    organization,
    project,
    projects,
    environments,
    environment,
    refreshEnvironments,
    environmentId,
    projectId,
    onEnvironment,
    onProject: computed(() => routeProjectId.value !== null),
    status,
    now,
    activeId: computed(() =>
      activeNavId(
        route.path,
        mounted.value && navOverride.value?.path === route.path
          ? navOverride.value.id
          : null,
      ),
    ),
  };
}
