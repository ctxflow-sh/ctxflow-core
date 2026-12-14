import { ref } from "vue";
import {
  parseOrgRole,
  roles,
  type OrgRole,
  type Permissions,
} from "#shared/access";
import { useAuthClient } from "@/composables/useAuthClient";

const role = ref<OrgRole | null>(null);

/**
 * Role of the signed-in user in the active organization, for hiding actions
 * the server would refuse anyway (the server enforces, this only reflects).
 */
export function useOrgRole() {
  async function load(): Promise<void> {
    const { data } = await useAuthClient().organization.getActiveMemberRole();
    role.value = parseOrgRole(data?.role);
  }

  function can(permissions: Permissions): boolean {
    return (
      role.value !== null && roles[role.value].authorize(permissions).success
    );
  }

  return { role, load, can };
}
