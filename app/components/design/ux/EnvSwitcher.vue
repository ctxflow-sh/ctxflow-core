<script setup lang="ts">
/**
 * M8: one switcher for project and environment. The sidebar variant shows the project over the
 * environment with its status glyph; the bar variant is the "Production ▾" of the context bar.
 * Each environment of the menu carries its status, so a silent or rejected one shows before it
 * is opened.
 */
import {
  Check,
  ChevronDown,
  ChevronsUpDown,
  FolderKanban,
  Plus,
} from "@lucide/vue";
import IngestStatus from "@/components/design/ux/IngestStatus.vue";
import StatusDot from "@/components/design/ux/StatusDot.vue";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { SidebarMenuButton } from "@/components/ui/sidebar";
import { OTHER_PROJECT, PROJECT, type EnvironmentRow } from "@/design/ux-p3";

const props = defineProps<{
  environments: EnvironmentRow[];
  currentId: string;
  variant: "sidebar" | "bar";
}>();

const current = computed(
  () =>
    props.environments.find((e) => e.id === props.currentId) ??
    props.environments[0],
);
</script>

<template>
  <DropdownMenu>
    <DropdownMenuTrigger as-child>
      <SidebarMenuButton
        v-if="variant === 'sidebar'"
        size="lg"
        tooltip="Project and environment"
        class="border border-sidebar-border"
        data-testid="env-switcher"
      >
        <span class="flex min-w-0 flex-1 flex-col leading-tight">
          <span class="truncate text-xs text-muted-foreground">{{
            PROJECT.name
          }}</span>
          <span class="flex items-center gap-1.5 truncate font-medium">
            <StatusDot v-if="current" :state="current.status.state" />
            {{ current?.name }}
          </span>
        </span>
        <ChevronsUpDown class="ml-auto" />
      </SidebarMenuButton>
      <button
        v-else
        type="button"
        class="inline-flex items-center gap-1 rounded-md px-1.5 py-1 font-medium hover:bg-accent"
        data-testid="env-switcher-bar"
      >
        {{ current?.name
        }}<ChevronDown class="size-3.5 text-muted-foreground" />
      </button>
    </DropdownMenuTrigger>
    <DropdownMenuContent align="start" class="w-72" data-testid="env-menu">
      <DropdownMenuLabel class="text-xs text-muted-foreground">{{
        PROJECT.name
      }}</DropdownMenuLabel>
      <DropdownMenuItem
        v-for="e in environments"
        :key="e.id"
        as-child
        :data-testid="`env-option-${e.slug}`"
      >
        <NuxtLink to="/design/ux-health" class="flex items-center gap-2">
          <Check
            :class="[
              'size-4',
              e.id === currentId ? 'opacity-100' : 'opacity-0',
            ]"
          />
          <span class="flex-1">{{ e.name }}</span>
          <IngestStatus :status="e.status" keys-to="/design/ux-keys" compact />
        </NuxtLink>
      </DropdownMenuItem>
      <DropdownMenuItem as-child>
        <NuxtLink
          to="/design/ux-keys?state=project"
          class="text-muted-foreground"
          ><Plus />New environment</NuxtLink
        >
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      <DropdownMenuItem as-child>
        <NuxtLink to="/design/ux-health"
          ><FolderKanban />{{ OTHER_PROJECT.name }}</NuxtLink
        >
      </DropdownMenuItem>
      <DropdownMenuItem as-child>
        <NuxtLink
          to="/design/ux-keys?state=project"
          class="text-muted-foreground"
          >All projects</NuxtLink
        >
      </DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenu>
</template>
