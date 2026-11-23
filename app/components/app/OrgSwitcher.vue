<script setup lang="ts">
/** Active organization and switcher, at the top of the sidebar. */
import { toast } from "vue-sonner";
import { Building2, ChevronsUpDown, Plus } from "lucide-vue-next";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { SidebarMenuButton } from "@/components/ui/sidebar";
import { errorMessage } from "@/lib/errors";

const session = useSession();
const activeId = computed(() => session.value?.session.activeOrganizationId);

// Better Auth client calls are browser-only, so this loads after hydration.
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

async function select(organizationId: string): Promise<void> {
  if (organizationId === activeId.value) return;
  const { error } = await useAuthClient().organization.setActive({
    organizationId,
  });
  if (error) {
    toast.error(errorMessage(error, "Could not switch organization."));
    return;
  }
  useActiveEnvironment().clear();
  await loadSession();
  await refresh();
  await navigateTo("/projects");
  await refreshNuxtData();
}
</script>

<template>
  <DropdownMenu>
    <DropdownMenuTrigger as-child>
      <SidebarMenuButton tooltip="Organization" data-testid="org-switcher">
        <Building2 />
        <span class="flex-1 truncate" data-testid="org-active">{{
          active?.name ?? "Organization"
        }}</span>
        <ChevronsUpDown class="ml-auto" />
      </SidebarMenuButton>
    </DropdownMenuTrigger>
    <DropdownMenuContent align="start" class="w-56">
      <DropdownMenuLabel>Organizations</DropdownMenuLabel>
      <DropdownMenuItem
        v-for="o in organizations"
        :key="o.id"
        :data-testid="`org-option-${o.slug}`"
        @select="select(o.id)"
      >
        {{ o.name }}
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      <DropdownMenuItem as-child data-testid="org-new">
        <NuxtLink to="/onboarding?new"><Plus />New organization</NuxtLink>
      </DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenu>
</template>
