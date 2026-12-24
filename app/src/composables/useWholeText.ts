import { useQuery } from "@tanstack/vue-query";
import { computed, ref, toValue, type MaybeRefOrGetter } from "vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { getTurnTextOptions } from "@/generated/api/@tanstack/vue-query.gen";

/**
 * The whole texts of a turn, read only when the person asks for one the chat cut. With `original`, the texts as
 * they are stored, read at once; with `lazy`, which only applies with `original`, they are read when `asked` is set.
 */
export function useWholeText(
  turnRef: MaybeRefOrGetter<string>,
  original = false,
  lazy = false,
) {
  const view = useEnvironmentView();
  const asked = ref(original && !lazy);
  const query = useQuery(
    computed(() => ({
      ...getTurnTextOptions({
        path: {
          environmentId: view.environmentId,
          turnRef: toValue(turnRef),
        },
        ...(original && { query: { original } }),
      }),
      enabled: asked.value,
    })),
  );
  return { asked, query, whole: query.data };
}
