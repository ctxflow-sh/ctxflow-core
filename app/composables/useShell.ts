import { useDocumentVisibility, useIntervalFn, useMounted } from "@vueuse/core";
import { activeNavId } from "@/lib/nav";

/** Name of the state a page sets to mark another sidebar item than its route says (the turn of a step). */
const NAV_OVERRIDE_STATE = "nav-override";

/** The sidebar item a page marks instead of the one of its route, and the path of the page that set it. */
interface NavOverride {
  id: string;
  path: string;
}

/**
 * The override of the page on screen; null for the route's own item. It carries its path, so the
 * override of a page that is leaving never marks the page that comes next.
 */
export function useNavOverride() {
  return useState<NavOverride | null>(NAV_OVERRIDE_STATE, () => null);
}

/** How often the status line looks again (the page itself polls faster until the first data). */
const STATUS_POLL_MS = 30_000;

/** Key of the project list of the switcher: refresh it after creating a project. */
export const SHELL_PROJECTS_KEY = "shell-projects";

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

  const { data: environments, refresh: refreshEnvironments } =
    useProjectEnvironments(projectId);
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
  const { data: projects } = useAsyncData(SHELL_PROJECTS_KEY, () =>
    fetcher<{ id: string; name: string; slug: string }[]>("/api/projects"),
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
