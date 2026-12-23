import { useQuery } from "@tanstack/vue-query";
import { computed, ref, toValue, type MaybeRefOrGetter } from "vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { getTurnTextOptions } from "@/generated/api/@tanstack/vue-query.gen";

/** The whole texts of a turn, read only when the person asks for one the chat cut. */
export function useWholeText(turnRef: MaybeRefOrGetter<string>) {
  const view = useEnvironmentView();
  const asked = ref(false);
  const query = useQuery(
    computed(() => ({
      ...getTurnTextOptions({
        path: {
          environmentId: view.environmentId,
          turnRef: toValue(turnRef),
        },
      }),
      enabled: asked.value,
    })),
  );
  return { asked, query, whole: query.data };
}
