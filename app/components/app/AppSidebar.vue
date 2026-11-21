<script setup lang="ts">
/** App navigation sidebar. Collapses to an icon rail. */
import type { Component } from "vue";
import { House, LogOut, Palette } from "lucide-vue-next";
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
    label: "System",
    items: [{ to: "/ui-kit", label: "UI kit", icon: Palette }],
  },
];

const route = useRoute();
const authClient = useAuthClient();
const headers = useRequestHeaders(["cookie"]);
const { data: session } = await useAsyncData("session", async () => {
  const { data } = await authClient.getSession({ fetchOptions: { headers } });
  return data;
});

async function signOut(): Promise<void> {
  await authClient.signOut();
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
      <SidebarGroup v-for="group in NAV" :key="group.label">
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
                :is-active="route.path === item.to"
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
