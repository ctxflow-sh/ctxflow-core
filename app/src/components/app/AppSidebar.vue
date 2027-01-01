<script setup lang="ts">
/**
 * App navigation: organization switcher (with the organization pages), one project and
 * environment switcher with its status glyph (and the project pages), the views of that
 * environment in two groups, and a one-row user menu in the footer (account, the environment
 * settings, the project settings, docs, theme, sign out). Exactly one item is active, by id. Collapses to an icon rail; under 768 px it is a sheet
 * opened from the context bar.
 */
import type { Shell } from "@/composables/useShell";
import { useOrgRole } from "@/composables/useOrgRole";
import { useDemoAgentStatus, useDemoProject } from "@/composables/useDemoAgent";
import { RouterLink, useRoute } from "vue-router";
import { computed, ref, watch } from "vue";
import { useStorage } from "@vueuse/core";
import { ChevronRight } from "@lucide/vue";
import {
  CollapsibleContent,
  CollapsibleRoot,
  CollapsibleTrigger,
} from "reka-ui";
import {
  ACCOUNT_NAV,
  DEMO_NAV,
  ENVIRONMENT_NAV_GROUPS,
  ENVIRONMENT_SETTINGS_NAV,
  PROJECT_NAV,
  PROJECT_SETTINGS_NAV,
  environmentNavHref,
  environmentPath,
  projectPath,
  type EnvironmentNavGroup,
} from "@/lib/nav";
import { useAlertRules } from "@/composables/useAlertData";
import { plural } from "@/lib/format";
import EnvSwitcher from "@/components/app/EnvSwitcher.vue";
import OrgSwitcher from "@/components/app/OrgSwitcher.vue";
import UserIdentity from "@/components/app/UserIdentity.vue";
import UserMenuContent from "@/components/app/UserMenuContent.vue";
import {
  DropdownMenu,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
import CtxflowLogo from "@/components/brand/CtxflowLogo.vue";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
  useSidebar,
} from "@/components/ui/sidebar";

const props = defineProps<{
  shell: Shell;
}>();

const { isMobile, setOpenMobile } = useSidebar();
const route = useRoute();
// The sheet closes when a link is followed.
watch(
  () => route.fullPath,
  () => {
    if (isMobile.value) setOpenMobile(false);
  },
);

const { can } = useOrgRole();
/** The project pages the role may open. */
const projectItems = computed(() =>
  PROJECT_NAV.filter((item) => can(item.permission)),
);
const demoStatus = useDemoAgentStatus();
const environmentId = computed(() => props.shell.environmentId.value);
const projectId = computed(() => props.shell.projectId.value);
const { project: demoProject } = useDemoProject();
/** The chat demo entry: the demo agent can chat and the active project is the organization's demo project. */
const showDemoNav = computed(
  () =>
    demoStatus.data.value?.chat === true &&
    projectId.value !== null &&
    projectId.value === demoProject.value?.id,
);
/** The rules of the environment shown that fire now (a silenced one does not count): the badge of Alerts. */
const alertRules = useAlertRules(
  () => projectId.value ?? "",
  () => environmentId.value ?? undefined,
  () => projectId.value !== null && environmentId.value !== null,
);
const firing = computed(
  () => alertRules.data.value?.filter((r) => r.state === "firing").length ?? 0,
);
/** Groups the user opened or closed, by label, kept in this browser; a group not in the map is open. */
const groupOpen = useStorage<Record<string, boolean>>(
  "ctxflow-nav-groups-open",
  {},
);
/** Label of a group the user closed but that is shown open because the active view is inside it. */
const forcedOpen = ref<string | null>(null);
watch(
  () => props.shell.activeId.value,
  (id) => {
    const group = ENVIRONMENT_NAV_GROUPS.find(
      (g) =>
        g.collapsible &&
        groupOpen.value[g.label ?? ""] === false &&
        g.items.some((i) => i.id === id),
    );
    forcedOpen.value = group?.label ?? null;
  },
  { immediate: true },
);
function isGroupOpen(group: EnvironmentNavGroup): boolean {
  if (!group.collapsible) return true;
  if (forcedOpen.value === group.label) return true;
  return groupOpen.value[group.label ?? ""] ?? true;
}
function setGroupOpen(group: EnvironmentNavGroup, open: boolean): void {
  forcedOpen.value = null;
  groupOpen.value[group.label ?? ""] = open;
}
/** A closed group that holds the active view: its trigger stands in for the hidden item. */
function hiddenActive(group: EnvironmentNavGroup): boolean {
  return (
    !isGroupOpen(group) &&
    group.items.some((i) => i.id === props.shell.activeId.value)
  );
}
/** Link of an item of the environment menu. */
function navHref(item: EnvironmentNavGroup["items"][number]): string {
  if (projectId.value === null || environmentId.value === null) return "/";
  return environmentNavHref(item, projectId.value, environmentId.value);
}
/** Link of an environment view; null while no environment is known. */
function hrefOf(segment: string): string | null {
  if (projectId.value === null || environmentId.value === null) return null;
  return environmentPath(projectId.value, environmentId.value, segment);
}

/**
 * Entries of the user menu. After Account go the settings: of the environment (keys included), only inside one,
 * and of the project (evals, model prices), on every page that has a project and for a role that may read them.
 */
const userMenuItems = computed(() => {
  const [account, ...rest] = ACCOUNT_NAV;
  const settingsHref = hrefOf(ENVIRONMENT_SETTINGS_NAV.segment);
  return [
    ...(account === undefined ? [] : [account]),
    ...(settingsHref === null
      ? []
      : [{ ...ENVIRONMENT_SETTINGS_NAV, href: settingsHref }]),
    ...PROJECT_SETTINGS_NAV.flatMap((item) =>
      projectId.value === null || !can(item.permission)
        ? []
        : [{ ...item, href: projectPath(projectId.value, item.segment) }],
    ),
    ...rest,
  ];
});
/** The settings entry of the user menu that is the active one, if any: the menu button stands in for it. */
const activeSettings = computed(() =>
  [ENVIRONMENT_SETTINGS_NAV, ...PROJECT_SETTINGS_NAV].find(
    (item) => item.id === props.shell.activeId.value,
  ),
);
</script>

<template>
  <Sidebar collapsible="icon" data-testid="sidebar">
    <SidebarHeader
      class="border-b border-sidebar-border p-1 group-data-[collapsible=icon]:p-2"
    >
      <RouterLink
        to="/"
        aria-label="ctxflow.sh"
        data-testid="sidebar-logo-link"
        class="flex h-8 items-center px-2 transition-opacity hover:opacity-80"
      >
        <CtxflowLockup
          :size="18"
          class="group-data-[collapsible=icon]:hidden"
        />
        <CtxflowLogo
          variant="node"
          :size="20"
          class="hidden group-data-[collapsible=icon]:block"
        />
      </RouterLink>
    </SidebarHeader>
    <SidebarContent>
      <SidebarGroup class="gap-1.5">
        <SidebarMenu>
          <SidebarMenuItem
            ><OrgSwitcher :active-item-id="shell.activeId.value"
          /></SidebarMenuItem>
          <SidebarMenuItem
            v-if="
              shell.project.value &&
              environmentId !== null &&
              shell.environment.value
            "
          >
            <EnvSwitcher
              :project="shell.project.value"
              :projects="shell.projects.value ?? []"
              :environments="shell.environments.value ?? []"
              :current-id="environmentId"
              :live-status="shell.status.value"
              :now="shell.now.value"
              variant="sidebar"
              @open="shell.refreshEnvironments()"
            />
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarGroup>
      <SidebarGroup v-if="showDemoNav" class="py-0">
        <SidebarGroupContent>
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton
                as-child
                :is-active="DEMO_NAV.id === shell.activeId.value"
                :tooltip="DEMO_NAV.label"
                class="border-gradient-brand [--gradient-fill:var(--sidebar)]"
              >
                <RouterLink
                  :to="DEMO_NAV.href"
                  :aria-current="
                    DEMO_NAV.id === shell.activeId.value ? 'page' : undefined
                  "
                  :data-testid="`nav-${DEMO_NAV.id}`"
                >
                  <component :is="DEMO_NAV.icon" />
                  <span>{{ DEMO_NAV.label }}</span>
                  <span
                    class="ml-auto rounded-full bg-primary/15 px-1.5 font-mono text-[10px] leading-4 tracking-wide text-primary uppercase group-data-[collapsible=icon]:hidden"
                    >Live</span
                  >
                </RouterLink>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarGroupContent>
      </SidebarGroup>
      <template v-if="projectId !== null && environmentId !== null">
        <SidebarGroup
          v-for="group in ENVIRONMENT_NAV_GROUPS"
          :key="group.label ?? 'observe'"
          class="py-0"
        >
          <CollapsibleRoot
            class="group/collapsible"
            :open="isGroupOpen(group)"
            @update:open="setGroupOpen(group, $event)"
          >
            <CollapsibleTrigger
              v-if="group.collapsible && group.label"
              as-child
            >
              <SidebarGroupLabel
                as="button"
                type="button"
                :data-testid="`nav-group-${group.label.toLowerCase()}`"
                :data-active="hiddenActive(group)"
                class="h-6 w-full cursor-pointer justify-between group-data-[collapsible=icon]:hidden data-[active=true]:font-semibold data-[active=true]:text-sidebar-accent-foreground font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase hover:text-foreground"
              >
                {{ group.label
                }}<span v-if="hiddenActive(group)" class="sr-only"
                  >(current section)</span
                >
                <ChevronRight
                  class="transition-transform group-data-[state=open]/collapsible:rotate-90"
                />
              </SidebarGroupLabel>
            </CollapsibleTrigger>
            <SidebarGroupLabel
              v-else-if="group.label"
              class="h-6 font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase group-data-[collapsible=icon]:hidden"
              >{{ group.label }}</SidebarGroupLabel
            >
            <CollapsibleContent
              force-mount
              class="data-[state=closed]:hidden group-data-[collapsible=icon]:block!"
            >
              <SidebarGroupContent>
                <SidebarMenu class="gap-0.5">
                  <SidebarMenuItem v-for="item in group.items" :key="item.id">
                    <SidebarMenuButton
                      as-child
                      :is-active="item.id === shell.activeId.value"
                      :tooltip="item.label"
                    >
                      <RouterLink
                        :to="navHref(item)"
                        :aria-current="
                          item.id === shell.activeId.value ? 'page' : undefined
                        "
                        :data-testid="`nav-${item.id}`"
                      >
                        <component :is="item.icon" />
                        <span>{{ item.label }}</span>
                      </RouterLink>
                    </SidebarMenuButton>
                    <SidebarMenuBadge
                      v-if="item.id === 'alerts' && firing > 0"
                      class="text-destructive"
                      data-testid="nav-alerts-badge"
                    >
                      <span
                        aria-hidden="true"
                        class="group-data-[collapsible=icon]:hidden"
                        >{{ firing }}</span
                      >
                      <span class="sr-only"
                        >{{ plural(firing, "rule") }} firing</span
                      >
                    </SidebarMenuBadge>
                  </SidebarMenuItem>
                </SidebarMenu>
              </SidebarGroupContent>
            </CollapsibleContent>
          </CollapsibleRoot>
        </SidebarGroup>
      </template>
      <SidebarGroup
        v-if="projectId !== null && projectItems.length > 0"
        class="py-0"
      >
        <SidebarGroupLabel
          class="h-6 font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase group-data-[collapsible=icon]:hidden"
          >Project</SidebarGroupLabel
        >
        <SidebarGroupContent>
          <SidebarMenu class="gap-0.5">
            <SidebarMenuItem v-for="item in projectItems" :key="item.id">
              <SidebarMenuButton
                as-child
                :is-active="item.id === shell.activeId.value"
                :tooltip="item.label"
              >
                <RouterLink
                  :to="projectPath(projectId, item.segment)"
                  :aria-current="
                    item.id === shell.activeId.value ? 'page' : undefined
                  "
                  :data-testid="`nav-${item.id}`"
                >
                  <component :is="item.icon" />
                  <span>{{ item.label }}</span>
                </RouterLink>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarGroupContent>
      </SidebarGroup>
    </SidebarContent>
    <SidebarFooter
      class="border-t border-sidebar-border p-1 group-data-[collapsible=icon]:p-2"
    >
      <SidebarMenu>
        <SidebarMenuItem>
          <DropdownMenu>
            <DropdownMenuTrigger as-child>
              <SidebarMenuButton
                :tooltip="
                  activeSettings
                    ? `${activeSettings.label} settings`
                    : 'Account'
                "
                data-testid="user-menu"
                :is-active="
                  shell.activeId.value === 'account' ||
                  shell.activeId.value === 'notifications' ||
                  activeSettings !== undefined
                "
              >
                <UserIdentity />
              </SidebarMenuButton>
            </DropdownMenuTrigger>
            <UserMenuContent
              side="top"
              align="start"
              class="w-(--reka-dropdown-menu-trigger-width) min-w-56"
              :items="userMenuItems"
              :active-id="shell.activeId.value"
            />
          </DropdownMenu>
        </SidebarMenuItem>
      </SidebarMenu>
    </SidebarFooter>
    <SidebarRail />
  </Sidebar>
</template>
