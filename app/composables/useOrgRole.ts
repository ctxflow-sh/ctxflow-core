import { ORG_ROLES, roles, type OrgRole } from "../../shared/access";
import type { Permissions } from "../../server/utils/require-permission";

/**
 * Role of the signed-in user in the active organization, for hiding actions
 * the server would refuse anyway (the server enforces, this only reflects).
 */
export function useOrgRole() {
  const role = useState<OrgRole | null>("org-role", () => null);

  async function load(): Promise<void> {
    const { data } = await useAuthClient().organization.getActiveMemberRole();
    role.value = ORG_ROLES.find((r) => r === data?.role) ?? null;
  }

  function can(permissions: Permissions): boolean {
    return (
      role.value !== null && roles[role.value].authorize(permissions).success
    );
  }

  return { role, load, can };
}
