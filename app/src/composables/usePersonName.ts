import { useFullOrganization } from "@/composables/useFullOrganization";

/** Names the author the server records by id: a member, or a service key. */
export function usePersonName(): (id: string | null) => string {
  const organization = useFullOrganization();
  return (id) => {
    if (id === null) return "Unknown";
    if (id.startsWith("service:")) return "A service key";
    const member = organization.data.value?.members.find(
      (m) => m.userId === id,
    );
    if (member === undefined) return "A former member";
    return member.user.name || member.user.email;
  };
}
