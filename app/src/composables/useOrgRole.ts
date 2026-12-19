import { ref } from "vue";
import {
  parseOrgRole,
  roleAllows,
  type OrgRole,
  type Permissions,
} from "#shared/access";
import { getActiveMemberRole } from "@/generated/api/sdk.gen";

const role = ref<OrgRole | null>(null);

/**
 * Role of the signed-in user in the active organization, for hiding actions
 * the server would refuse anyway (the server enforces, this only reflects).
 */
export function useOrgRole() {
  async function load(): Promise<void> {
    const { data } = await getActiveMemberRole();
    role.value = parseOrgRole(data?.role);
  }

  function can(permissions: Permissions): boolean {
    return role.value !== null && roleAllows(role.value, permissions);
  }

  return { role, load, can };
}
