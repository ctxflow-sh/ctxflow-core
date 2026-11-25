/** Organizations of the signed-in user and the active one. Browser-only: Better Auth calls need the client. */
export function useOrganizations() {
  const session = useSession();
  const activeId = computed(() => session.value?.session.activeOrganizationId);
  const { data: organizations, refresh } = useAsyncData(
    "organizations",
    async () => {
      const { data } = await useAuthClient().organization.list();
      return data ?? [];
    },
    { server: false, watch: [activeId] },
  );
  const active = computed(() =>
    organizations.value?.find((o) => o.id === activeId.value),
  );
  return { activeId, organizations, active, refresh };
}
