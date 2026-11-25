<script setup lang="ts">
/**
 * M8 mockup shell (replaces the default layout on the phase-3 pages): sidebar per the new IA with
 * exactly one active item, the project and environment switcher, and the context bar
 * "Acme Bank / Support agent / Production ▾ · ● receiving 2 min ago · 7 d ▾". Under 768 px the
 * sidebar is a sheet opened from the bar. `environment` null: an organization page (Projects,
 * first run), where the bar shows no environment, status or range.
 */
import {
  Building2,
  ChevronDown,
  ChevronsUpDown,
  LogOut,
  Plus,
} from "@lucide/vue";
import CtxflowLockup from "@/components/brand/CtxflowLockup.vue";
import CtxflowLogo from "@/components/brand/CtxflowLogo.vue";
import ThemeToggle from "@/components/app/ThemeToggle.vue";
import EnvSwitcher from "@/components/design/ux/EnvSwitcher.vue";
import IngestStatus from "@/components/design/ux/IngestStatus.vue";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarRail,
  SidebarTrigger,
} from "@/components/ui/sidebar";
import {
  ENVIRONMENTS,
  ORG,
  ORGS,
  PROJECT,
  SHELL_FOOTER,
  SHELL_NAV,
  type EnvironmentRow,
} from "@/design/ux-p3";

const props = withDefaults(
  defineProps<{
    /** Id of the one active sidebar item; null for none. */
    active: string | null;
    environments?: EnvironmentRow[];
    /** Current environment id; null on organization pages. */
    environment?: string | null;
  }>(),
  { environments: () => ENVIRONMENTS, environment: undefined },
);

const envId = computed(() =>
  props.environment === undefined
    ? (props.environments[0]?.id ?? null)
    : props.environment,
);
/** The sidebar keeps the last environment's views on organization pages too. */
const sidebarEnvId = computed(
  () => envId.value ?? props.environments[0]?.id ?? null,
);
const current = computed(
  () => props.environments.find((e) => e.id === envId.value) ?? null,
);
const RANGES = ["24 h", "7 d", "30 d", "Custom…"] as const;
</script>

<template>
  <SidebarProvider>
    <Sidebar collapsible="icon" data-testid="ux-sidebar">
      <SidebarHeader class="border-b border-sidebar-border">
        <NuxtLink
          to="/design/ux-health"
          aria-label="ctxflow"
          class="flex h-10 items-center px-2"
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
            <SidebarMenuItem>
              <DropdownMenu>
                <DropdownMenuTrigger as-child>
                  <SidebarMenuButton
                    tooltip="Organization"
                    data-testid="org-switcher"
                  >
                    <Building2 />
                    <span class="flex-1 truncate">{{ ORG.name }}</span>
                    <ChevronsUpDown class="ml-auto" />
                  </SidebarMenuButton>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" class="w-56">
                  <DropdownMenuLabel>Organizations</DropdownMenuLabel>
                  <DropdownMenuItem v-for="o in ORGS" :key="o.id">{{
                    o.name
                  }}</DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem><Plus />New organization</DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            </SidebarMenuItem>
            <SidebarMenuItem v-if="sidebarEnvId !== null">
              <EnvSwitcher
                :environments="environments"
                :current-id="sidebarEnvId"
                variant="sidebar"
              />
            </SidebarMenuItem>
          </SidebarMenu>
        </SidebarGroup>
        <template v-if="sidebarEnvId !== null">
          <SidebarGroup
            v-for="group in SHELL_NAV"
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
                    :is-active="item.id === active"
                    :tooltip="item.label"
                  >
                    <NuxtLink
                      :to="item.mock"
                      :aria-current="item.id === active ? 'page' : undefined"
                      :data-testid="`ux-nav-${item.id}`"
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
      </SidebarContent>
      <SidebarFooter class="border-t border-sidebar-border">
        <SidebarMenu>
          <SidebarMenuItem v-for="item in SHELL_FOOTER" :key="item.id">
            <SidebarMenuButton
              as-child
              size="sm"
              :is-active="item.id === active"
              :tooltip="item.label"
            >
              <NuxtLink
                :to="item.mock"
                :aria-current="item.id === active ? 'page' : undefined"
                :data-testid="`ux-nav-${item.id}`"
              >
                <component :is="item.icon" />
                <span>{{ item.label }}</span>
              </NuxtLink>
            </SidebarMenuButton>
          </SidebarMenuItem>
          <SidebarMenuItem>
            <SidebarMenuButton size="sm" tooltip="Sign out">
              <LogOut />
              <span class="truncate text-xs text-muted-foreground"
                >ana@acme-bank.test</span
              >
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
    <SidebarInset class="min-w-0">
      <header
        class="sticky top-0 z-10 flex h-14 shrink-0 items-center gap-2 border-b border-border bg-background/90 px-3 backdrop-blur sm:px-4"
        data-testid="context-bar"
      >
        <SidebarTrigger data-testid="sidebar-trigger" />
        <nav
          aria-label="Context"
          class="flex min-w-0 items-center gap-1 text-sm"
        >
          <span class="hidden text-muted-foreground lg:inline">{{
            ORG.name
          }}</span>
          <span class="hidden text-muted-foreground/60 lg:inline">/</span>
          <span
            :class="[
              'truncate',
              current
                ? 'hidden text-muted-foreground sm:inline'
                : 'font-medium',
            ]"
            >{{ PROJECT.name }}</span
          >
          <template v-if="current && envId !== null">
            <span class="hidden text-muted-foreground/60 sm:inline">/</span>
            <EnvSwitcher
              :environments="environments"
              :current-id="envId"
              variant="bar"
            />
            <span class="text-muted-foreground/60" aria-hidden="true">·</span>
            <span class="hidden sm:contents">
              <IngestStatus
                :status="current.status"
                keys-to="/design/ux-keys"
              />
            </span>
            <span class="contents sm:hidden">
              <IngestStatus
                :status="current.status"
                keys-to="/design/ux-keys"
                compact
              />
            </span>
          </template>
        </nav>
        <div class="flex-1" />
        <DropdownMenu v-if="current">
          <DropdownMenuTrigger as-child>
            <button
              type="button"
              class="inline-flex shrink-0 items-center gap-1 rounded-md border border-border px-2 py-1 text-sm whitespace-nowrap tabular-nums hover:bg-accent"
              data-testid="range-picker"
            >
              7 d<ChevronDown class="size-3.5 text-muted-foreground" />
            </button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem v-for="r in RANGES" :key="r">{{
              r
            }}</DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        <ThemeToggle class="hidden sm:inline-flex" />
      </header>
      <!-- SidebarInset is the <main>: no nested main (audit m-finding). -->
      <div class="min-w-0 flex-1 p-4 sm:p-8" data-testid="ux-main">
        <slot name="mockup" />
        <slot />
      </div>
    </SidebarInset>
  </SidebarProvider>
</template>
