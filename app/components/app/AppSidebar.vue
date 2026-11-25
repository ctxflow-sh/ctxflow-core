<script setup lang="ts">
/** App navigation sidebar. Collapses to an icon rail. */
import type { Component } from "vue";
import { toast } from "vue-sonner";
import { FolderKanban, House, LogOut, Palette, Users } from "lucide-vue-next";
import { ENVIRONMENT_NAV, environmentPath } from "@/lib/nav";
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
} from "@/components/ui/sidebar";

interface NavItem {
  to: string;
  label: string;
  icon: Component;
}

const NAV: { label: string; items: NavItem[] }[] = [
  { label: "Observe", items: [{ to: "/", label: "Overview", icon: House }] },
  {
    label: "Organization",
    items: [
      { to: "/projects", label: "Projects", icon: FolderKanban },
      { to: "/members", label: "Members", icon: Users },
    ],
  },
  // The internal pages are not routed in production builds (see nuxt.config.ts).
  ...(import.meta.dev
    ? [
        {
          label: "System",
          items: [{ to: "/ui-kit", label: "UI kit", icon: Palette }],
        },
      ]
    : []),
];

const route = useRoute();
const session = useSession();
const { active: activeEnvironment, clear: forgetEnvironment } =
  useActiveEnvironment();
/** Views of the environment on screen, else the one looked at last; none until one is opened. */
const environmentGroup = computed(() => {
  const { id, environmentId } = route.params;
  const env =
    typeof id === "string" && typeof environmentId === "string"
      ? { projectId: id, environmentId }
      : activeEnvironment.value;
  if (env === null) return null;
  return {
    label: "Environment",
    items: ENVIRONMENT_NAV.map((item) => ({
      to: environmentPath(env.projectId, env.environmentId, item.segment),
      label: item.label,
      icon: item.icon,
    })),
  };
});
/** Groups of the sidebar: the environment views follow "Observe". */
const groups = computed(() => {
  const [observe = { label: "Observe", items: [] }, ...rest] = NAV;
  return [
    observe,
    ...(environmentGroup.value === null ? [] : [environmentGroup.value]),
    ...rest,
  ];
});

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
  <Sidebar collapsible="icon">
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
      <SidebarGroup>
        <SidebarMenu>
          <SidebarMenuItem><OrgSwitcher /></SidebarMenuItem>
        </SidebarMenu>
      </SidebarGroup>
      <SidebarGroup v-for="group in groups" :key="group.label">
        <SidebarGroupLabel
          class="font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
        >
          {{ group.label }}
        </SidebarGroupLabel>
        <SidebarGroupContent>
          <SidebarMenu>
            <SidebarMenuItem v-for="item in group.items" :key="item.to">
              <SidebarMenuButton
                as-child
                :is-active="
                  route.path === item.to ||
                  (item.to !== '/' && route.path.startsWith(item.to + '/'))
                "
                :tooltip="item.label"
              >
                <NuxtLink :to="item.to" :data-testid="`nav-${item.to}`">
                  <component :is="item.icon" />
                  <span>{{ item.label }}</span>
                </NuxtLink>
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarGroupContent>
      </SidebarGroup>
    </SidebarContent>
    <SidebarFooter>
      <SidebarMenu>
        <SidebarMenuItem>
          <SidebarMenuButton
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
