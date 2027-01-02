<script setup lang="ts">
/** Active organization and switcher, at the top of the sidebar. */
import { usePendingOrganizations } from "@/composables/usePendingOrganizations";
import { useOrganizations } from "@/composables/useOrganizations";
import { useOrgRole } from "@/composables/useOrgRole";
import { useOrganizationChange } from "@/composables/useOrganizationChange";
import { setActiveOrganization } from "@/generated/api/sdk.gen";
import { RouterLink, useRouter } from "vue-router";
import { computed } from "vue";
import { toast } from "vue-sonner";
import { Building2, Check, ChevronsUpDown, Plus } from "@lucide/vue";
import { ORGANIZATION_NAV } from "@/lib/nav";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import OrgPendingGroup from "@/components/app/OrgPendingGroup.vue";
import { SidebarMenuButton } from "@/components/ui/sidebar";
import { errorMessage } from "@/lib/errors";

const props = defineProps<{
  /** Id of the active sidebar item: an organization page marks this switcher active. */
  activeItemId: string | null;
}>();
const pageActive = computed(() =>
  ORGANIZATION_NAV.some((i) => i.id === props.activeItemId),
);

const { can } = useOrgRole();
/** The organization pages the role may open. */
const navItems = computed(() =>
  ORGANIZATION_NAV.filter(
    (i) => i.permission === undefined || can(i.permission),
  ),
);

const afterOrganizationChange = useOrganizationChange();
const router = useRouter();
const { activeId, organizations, active, refresh } = useOrganizations();
const { pending: pendingOrganizations } = usePendingOrganizations();

async function select(organizationId: string): Promise<void> {
  if (organizationId === activeId.value) return;
  const { error } = await setActiveOrganization({
    body: { organizationId },
  });
  if (error) {
    toast.error(errorMessage(error, "Could not switch organization."));
    return;
  }
  await afterOrganizationChange();
  await refresh();
  await router.push("/projects");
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
        v-for="item in navItems"
        :key="item.id"
        as-child
        :data-testid="`nav-${item.id}`"
      >
        <RouterLink
          :to="item.href"
          :aria-current="item.id === props.activeItemId ? 'page' : undefined"
          ><component :is="item.icon" />{{ item.label
          }}<Check v-if="item.id === props.activeItemId" class="ml-auto"
        /></RouterLink>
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
      <OrgPendingGroup :organizations="pendingOrganizations" />
      <DropdownMenuSeparator />
      <DropdownMenuItem as-child data-testid="org-new">
        <RouterLink to="/onboarding?new"><Plus />New organization</RouterLink>
      </DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenu>
</template>
