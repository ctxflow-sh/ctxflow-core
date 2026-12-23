import { ref } from "vue";
import {
  parseOrgRole,
  roleAllows,
  type OrgRole,
  type Permissions,
} from "#shared/access";
import { getActiveMemberRole } from "@/generated/api/sdk.gen";

const role = ref<OrgRole | null>(null);
/** The last read of the role failed, and no earlier one is held. */
const failed = ref(false);

/**
 * Role of the signed-in user in the active organization, for hiding actions
 * the server would refuse anyway (the server enforces, this only reflects).
 */
export function useOrgRole() {
  async function load(): Promise<void> {
    failed.value = false;
    try {
      const { data, error } = await getActiveMemberRole();
      role.value = parseOrgRole(data?.role);
      failed.value = error !== undefined;
    } catch {
      role.value = null;
      failed.value = true;
    }
  }

  function can(permissions: Permissions): boolean {
    return role.value !== null && roleAllows(role.value, permissions);
  }

  return { role, failed, load, can };
}
