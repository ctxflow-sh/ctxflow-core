<script setup lang="ts">
/** Active organization and switcher, at the top of the sidebar. */
import { toast } from "vue-sonner";
import { Building2, Check, ChevronsUpDown, Plus } from "lucide-vue-next";
import { ORGANIZATION_NAV } from "@/lib/nav";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { SidebarMenuButton } from "@/components/ui/sidebar";
import { errorMessage } from "@/lib/errors";

const props = defineProps<{
  /** Id of the active sidebar item: an organization page marks this switcher active. */
  activeItemId: string | null;
}>();
const pageActive = computed(() =>
  ORGANIZATION_NAV.some((i) => i.id === props.activeItemId),
);

const { activeId, organizations, active, refresh } = useOrganizations();
const { pending: pendingOrganizations } = usePendingOrganizations();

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
      <SidebarMenuButton
        tooltip="Organization"
        :is-active="pageActive"
        data-testid="org-switcher"
      >
        <Building2 />
        <span class="flex-1 truncate" data-testid="org-active">{{
          active?.name ?? "Organization"
        }}</span>
        <ChevronsUpDown class="ml-auto" />
      </SidebarMenuButton>
    </DropdownMenuTrigger>
    <DropdownMenuContent align="start" class="w-56">
      <DropdownMenuItem
        v-for="item in ORGANIZATION_NAV"
        :key="item.id"
        as-child
        :data-testid="`nav-${item.id}`"
      >
        <NuxtLink
          :to="item.href"
          :aria-current="item.id === props.activeItemId ? 'page' : undefined"
          ><component :is="item.icon" />{{ item.label
          }}<Check v-if="item.id === props.activeItemId" class="ml-auto"
        /></NuxtLink>
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      <DropdownMenuLabel>Organizations</DropdownMenuLabel>
      <DropdownMenuItem
        v-for="o in organizations"
        :key="o.id"
        :data-testid="`org-option-${o.slug}`"
        @select="select(o.id)"
      >
        {{ o.name }}
      </DropdownMenuItem>
      <template v-if="pendingOrganizations.length">
        <DropdownMenuSeparator />
        <DropdownMenuGroup>
          <DropdownMenuLabel data-testid="org-pending-label"
            >Pending deletion</DropdownMenuLabel
          >
          <DropdownMenuItem
            v-for="o in pendingOrganizations"
            :key="o.id"
            as-child
            :data-testid="`org-pending-${o.id}`"
          >
            <NuxtLink
              :to="`/pending-organization/${encodeURIComponent(o.id)}`"
              class="text-muted-foreground"
              ><span class="truncate">{{ o.name }}</span></NuxtLink
            >
          </DropdownMenuItem>
        </DropdownMenuGroup>
      </template>
      <DropdownMenuSeparator />
      <DropdownMenuItem as-child data-testid="org-new">
        <NuxtLink to="/onboarding?new"><Plus />New organization</NuxtLink>
      </DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenu>
</template>
