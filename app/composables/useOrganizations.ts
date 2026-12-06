/** The fields of an organization that the app reads from Better Auth's list (JSON on the wire). */
interface OrganizationListItem {
  id: string;
  name: string;
  slug: string;
}

/**
 * Organizations of the signed-in user and the active one. Loaded on the server too (through the
 * in-process auth handler), so the first paint already names the active organization; one shared
 * key, `defer` so concurrent callers share one request, and the payload spares the browser a fetch.
 */
export function useOrganizations() {
  const session = useSession();
  const fetcher = useRequestFetch();
  const activeId = computed(() => session.value?.session.activeOrganizationId);
  // Set when the server could not read the list: the browser then asks again once mounted.
  const failedOnServer = useState("organizations-failed", () => false);
  const { data: organizations, refresh } = useAsyncData(
    "organizations",
    async () => {
      try {
        const list = await fetcher<OrganizationListItem[] | null>(
          "/api/auth/organization/list",
        );
        failedOnServer.value = false;
        return list ?? [];
      } catch (error) {
        console.warn("Could not load the organizations.", error);
        if (import.meta.server) failedOnServer.value = true;
        return [];
      }
    },
    { watch: [activeId], dedupe: "defer" },
  );
  onMounted(() => {
    if (failedOnServer.value) void refresh();
  });
  const active = computed(() =>
    organizations.value?.find((o) => o.id === activeId.value),
  );
  return { activeId, organizations, active, refresh };
}
