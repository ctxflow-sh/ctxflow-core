import { computed } from "vue";
import { useOrgRole } from "@/composables/useOrgRole";

/**
 * What the signed-in person may do with prompts, and why not. The reasons are empty while the role is unknown and
 * when the action is allowed.
 */
export function usePromptRights() {
  const { role, can } = useOrgRole();
  const canCreate = computed(() => can({ prompt: ["create"] }));
  const canPublish = computed(() => can({ prompt: ["publish"] }));
  const reason = (allowed: boolean, text: string): string =>
    role.value === null || allowed ? "" : text;
  return {
    canCreate,
    canPublish,
    createReason: computed(() =>
      reason(canCreate.value, "Your role can read prompts, not change them."),
    ),
    publishReason: computed(() =>
      reason(canPublish.value, "Only owners and admins publish prompts."),
    ),
  };
}
