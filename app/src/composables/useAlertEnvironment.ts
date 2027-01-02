/**
 * The environment the alerts pages are filtered by, in the `environment` query of the address: an id, or
 * {@link ALL_ENVIRONMENTS}. Without one it is the environment the person looked at last, else the first. Picking one
 * makes it the active environment, so the side menu follows.
 */
import { computed, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useActiveEnvironment } from "@/composables/useActiveEnvironment";
import { useProjectEnvironments } from "@/composables/useProjectEnvironments";
import { useQueryParam } from "@/composables/useQueryParam";
import { ALL_ENVIRONMENTS } from "@/lib/alerts";

/** The environment filter of the alerts pages of a project. */
export function useAlertEnvironment(projectId: string) {
  const route = useRoute();
  const router = useRouter();
  const param = useQueryParam();
  const { active, set } = useActiveEnvironment();
  const {
    data: environments,
    error,
    reload,
  } = useProjectEnvironments(projectId);

  /** The environment of a page that names none. */
  const fallback = computed(() => {
    const list = environments.value ?? [];
    const last =
      active.value?.projectId === projectId
        ? active.value.environmentId
        : undefined;
    return (list.find((e) => e.id === last) ?? list[0])?.id ?? "";
  });

  /** `all`, an environment id, or empty while the environments load. */
  const filter = computed(() => {
    const asked = param("environment");
    return asked === "" ? fallback.value : asked;
  });

  /** The environment to narrow a list to; undefined for all of them. */
  const environmentId = computed(() =>
    filter.value === ALL_ENVIRONMENTS ? undefined : filter.value,
  );

  watch(
    () => [filter.value, environments.value] as const,
    ([id, list]) => {
      if (list?.some((e) => e.id === id)) set({ projectId, environmentId: id });
    },
    { immediate: true },
  );

  async function select(id: string): Promise<void> {
    await router.replace({ query: { ...route.query, environment: id } });
  }

  function nameOf(id: string): string {
    return environments.value?.find((e) => e.id === id)?.name ?? id;
  }

  return {
    environments: computed(() => environments.value ?? []),
    /** False until the environments are read. */
    ready: computed(() => filter.value !== ""),
    error,
    reload,
    filter,
    environmentId,
    fallback,
    select,
    nameOf,
  };
}
