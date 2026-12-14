<script setup lang="ts">
/** Active organization and switcher, at the top of the sidebar. */
import { usePendingOrganizations } from "@/composables/usePendingOrganizations";
import { useEntitlements } from "@/composables/useEntitlements";
import { useOrganizations } from "@/composables/useOrganizations";
import { useActiveEnvironment } from "@/composables/useActiveEnvironment";
import { loadSession } from "@/composables/useSession";
import { useAuthClient } from "@/composables/useAuthClient";
import { useQueryClient } from "@tanstack/vue-query";
import { RouterLink, useRouter } from "vue-router";
import { computed } from "vue";
import { toast } from "vue-sonner";
import { Building2, Check, ChevronsUpDown, Plus } from "lucide-vue-next";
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

const queryClient = useQueryClient();
const router = useRouter();
const { entitlements } = useEntitlements();
const items = computed(() =>
  ORGANIZATION_NAV.filter(
    (i) => i.licenseOnly !== true || entitlements.value?.licenseSource === true,
  ),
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
  await router.push("/projects");
  await queryClient.invalidateQueries();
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
        v-for="item in items"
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
