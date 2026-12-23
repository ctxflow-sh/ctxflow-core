import { computed } from "vue";
import { useOrgRole } from "@/composables/useOrgRole";

/** What the signed-in person may do with judges: run them, and change their prompts. */
export function useEvaluatorRights() {
  const { can } = useOrgRole();
  return {
    canRun: computed(() => can({ evaluator: ["run"] })),
    canConfigure: computed(() => can({ evaluator: ["configure"] })),
  };
}
