import { useQuery } from "@tanstack/vue-query";
import { computed, toValue, type MaybeRefOrGetter } from "vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { getTurnOptions } from "@/generated/api/@tanstack/vue-query.gen";

/**
 * One turn of the environment of the page (none while `turnRef` is null), read once per ref (the cache is shared by every caller:
 * the redirect page, the turn blocks and the turn list ask for the same turn).
 */
export function useTurnDetail(turnRef: MaybeRefOrGetter<string | null>) {
  const view = useEnvironmentView();
  return useQuery(
    computed(() => ({
      ...getTurnOptions({
        path: {
          environmentId: view.environmentId,
          turnRef: toValue(turnRef) ?? "",
        },
      }),
      enabled: view.ready.value && toValue(turnRef) !== null,
    })),
  );
}
