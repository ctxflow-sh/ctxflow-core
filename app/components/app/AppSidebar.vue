<script setup lang="ts">
/**
 * App navigation: organization switcher, one project and environment switcher with its status
 * glyph, the views of that environment in three groups, and the organization links with the user
 * in the footer. Exactly one item is active, by id. Collapses to an icon rail; under 768 px it is
 * a sheet opened from the context bar.
 */
import { toast } from "vue-sonner";
import { LogOut } from "@lucide/vue";
import {
  ENVIRONMENT_NAV_GROUPS,
  ORGANIZATION_NAV,
  PROJECT_NAV,
  environmentPath,
  projectPath,
} from "@/lib/nav";
import EnvSwitcher from "@/components/app/EnvSwitcher.vue";
import OrgSwitcher from "@/components/app/OrgSwitcher.vue";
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
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
  useSidebar,
} from "@/components/ui/sidebar";

const props = defineProps<{
  shell: ReturnType<typeof useShell>;
}>();

const session = useSession();
const { clear: forgetEnvironment } = useActiveEnvironment();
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
const environmentId = computed(() => props.shell.environmentId.value);
const projectId = computed(() => props.shell.projectId.value);
/** Link of an environment view; null while no environment is known. */
function hrefOf(segment: string): string | null {
  if (projectId.value === null || environmentId.value === null) return null;
  return environmentPath(projectId.value, environmentId.value, segment);
}

async function signOut(): Promise<void> {
  const { error } = await useAuthClient().signOut();
  if (error) {
    toast.error("Could not sign out. Please try again.");
    return;
  }
  forgetEnvironment();
  session.value = null;
  await navigateTo("/login");
}
</script>

<template>
  <Sidebar collapsible="icon" data-testid="sidebar">
    <SidebarHeader class="border-b border-sidebar-border">
      <NuxtLink
        to="/"
        aria-label="ctxflow"
        data-testid="sidebar-logo-link"
        class="flex h-10 items-center px-2 transition-opacity hover:opacity-80"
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
      </NuxtLink>
    </SidebarHeader>
    <SidebarContent>
      <SidebarGroup class="gap-1.5">
        <SidebarMenu>
          <SidebarMenuItem><OrgSwitcher /></SidebarMenuItem>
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
      <template v-if="projectId !== null && environmentId !== null">
        <SidebarGroup
          v-for="group in ENVIRONMENT_NAV_GROUPS"
          :key="group.label ?? 'observe'"
          class="py-1"
        >
          <SidebarGroupLabel
            v-if="group.label"
            class="font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
            >{{ group.label }}</SidebarGroupLabel
          >
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarMenuItem v-for="item in group.items" :key="item.id">
                <SidebarMenuButton
                  as-child
                  :is-active="item.id === shell.activeId.value"
                  :tooltip="item.label"
                >
                  <NuxtLink
                    :to="hrefOf(item.segment) ?? '/'"
                    :aria-current="
                      item.id === shell.activeId.value ? 'page' : undefined
                    "
                    :data-testid="`nav-${item.id}`"
                  >
                    <component :is="item.icon" />
                    <span>{{ item.label }}</span>
                  </NuxtLink>
                </SidebarMenuButton>
              </SidebarMenuItem>
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
      </template>
      <SidebarGroup
        v-if="projectId !== null && can({ project: ['erase'] })"
        class="py-1"
      >
        <SidebarGroupLabel
          class="font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
          >Project</SidebarGroupLabel
        >
        <SidebarGroupContent>
          <SidebarMenu>
            <SidebarMenuItem v-for="item in PROJECT_NAV" :key="item.id">
              <SidebarMenuButton
                as-child
                :is-active="item.id === shell.activeId.value"
                :tooltip="item.label"
              >
                <NuxtLink
                  :to="projectPath(projectId, item.segment)"
                  :aria-current="
                    item.id === shell.activeId.value ? 'page' : undefined
                  "
                  :data-testid="`nav-${item.id}`"
                >
                  <component :is="item.icon" />
                  <span>{{ item.label }}</span>
                </NuxtLink>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarGroupContent>
      </SidebarGroup>
    </SidebarContent>
    <SidebarFooter class="border-t border-sidebar-border">
      <SidebarMenu>
        <SidebarMenuItem v-for="item in ORGANIZATION_NAV" :key="item.id">
          <SidebarMenuButton
            as-child
            size="sm"
            :is-active="item.id === shell.activeId.value"
            :tooltip="item.label"
          >
            <NuxtLink
              :to="item.href"
              :aria-current="
                item.id === shell.activeId.value && route.path !== '/'
                  ? 'page'
                  : undefined
              "
              :data-testid="`nav-${item.id}`"
            >
              <component :is="item.icon" />
              <span>{{ item.label }}</span>
            </NuxtLink>
          </SidebarMenuButton>
        </SidebarMenuItem>
        <SidebarMenuItem>
          <SidebarMenuButton
            size="sm"
            tooltip="Sign out"
            data-testid="sign-out"
            @click="signOut"
          >
            <LogOut />
            <span class="flex min-w-0 flex-col text-left leading-tight">
              <span class="truncate text-xs" data-testid="user-email">{{
                session?.user.email
              }}</span>
              <span class="text-[11px] text-muted-foreground">Sign out</span>
            </span>
          </SidebarMenuButton>
        </SidebarMenuItem>
      </SidebarMenu>
    </SidebarFooter>
    <SidebarRail />
  </Sidebar>
</template>
