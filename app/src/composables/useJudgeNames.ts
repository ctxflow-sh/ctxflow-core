import { useQuery } from "@tanstack/vue-query";
import { computed, toValue, type MaybeRefOrGetter } from "vue";
import { listEvaluatorsOptions } from "@/generated/api/@tanstack/vue-query.gen";
import { useOrgRole } from "@/composables/useOrgRole";

/** The names of the judges of a project by evaluator id; read only when `wanted`. */
export function useJudgeNames(
  projectId: string,
  wanted: MaybeRefOrGetter<boolean>,
) {
  const { can } = useOrgRole();
  const query = useQuery(
    computed(() => ({
      ...listEvaluatorsOptions({ path: { projectId } }),
      enabled: toValue(wanted) && can({ evaluator: ["read"] }),
    })),
  );
  return computed(
    () => new Map((query.data.value ?? []).map((e) => [e.id, e.name])),
  );
}
