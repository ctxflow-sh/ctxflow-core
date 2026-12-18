<script setup lang="ts">
/**
 * One switcher for project and environment. The sidebar variant shows the project over the
 * environment with its status glyph; the bar variant is the "Production ▾" of the context bar.
 * Each environment of the menu carries its status, so a silent or rejected one shows before it
 * is opened.
 */
import { RouterLink } from "vue-router";
import { computed } from "vue";
import {
  Check,
  ChevronDown,
  ChevronsUpDown,
  FolderKanban,
  Plus,
  Settings,
} from "@lucide/vue";
import { glyphOf } from "#shared/environment-status";
import IngestStatus from "@/components/app/IngestStatus.vue";
import StatusDot from "@/components/app/StatusDot.vue";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { SidebarMenuButton } from "@/components/ui/sidebar";
import { environmentPath } from "@/lib/nav";
import type {
  EnvironmentsRowBody as EnvironmentRow,
  EnvironmentsStatusBody as EnvironmentStatus,
} from "@/generated/api/types.gen";

const props = defineProps<{
  project: { id: string; name: string };
  projects: readonly { id: string; name: string }[];
  environments: readonly EnvironmentRow[];
  currentId: string;
  /** Live status of the current environment: the list row is older than the polling. */
  liveStatus: EnvironmentStatus | null;
  now: number | null;
  variant: "sidebar" | "bar";
}>();
/** The menu opened: the other rows refresh (they are only as new as the last list load). */
const emit = defineEmits<{ open: [] }>();

const current = computed(
  () => props.environments.find((e) => e.id === props.currentId) ?? null,
);
/** Status of a row: the live one for the current environment. */
function statusOf(row: EnvironmentRow): EnvironmentStatus {
  return row.id === props.currentId && props.liveStatus !== null
    ? props.liveStatus
    : row.status;
}
const glyph = computed(() => {
  const status =
    current.value === null ? props.liveStatus : statusOf(current.value);
  return status === null ? null : glyphOf(status);
});
const others = computed(() =>
  props.projects.filter((p) => p.id !== props.project.id),
);
/** Menu entries open the environment root; Keys lives in the project page until phase 3b. */
const keysTo = computed(() => `/projects/${props.project.id}`);
</script>

<template>
  <DropdownMenu @update:open="(open: boolean) => open && emit('open')">
    <DropdownMenuTrigger as-child>
      <SidebarMenuButton
        v-if="variant === 'sidebar'"
        size="lg"
        tooltip="Project and environment"
        class="h-10 border border-sidebar-border"
        data-testid="env-switcher"
      >
        <span class="flex min-w-0 flex-1 flex-col leading-tight">
          <span
            class="truncate text-xs text-muted-foreground"
            data-testid="env-switcher-project"
            >{{ project.name }}</span
          >
          <span class="flex items-center gap-1.5 truncate font-medium">
            <StatusDot v-if="glyph" :state="glyph.state" :tone="glyph.tone" />
            <span data-testid="env-switcher-name">{{ current?.name }}</span>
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
        <span data-testid="env-bar-name">{{ current?.name }}</span><ChevronDown
          class="size-3.5 text-muted-foreground"
        />
      </button>
    </DropdownMenuTrigger>
    <DropdownMenuContent align="start" class="w-72" data-testid="env-menu">
      <DropdownMenuLabel class="text-xs text-muted-foreground">{{
        project.name
      }}</DropdownMenuLabel>
      <DropdownMenuItem
        v-for="e in environments"
        :key="e.id"
        as-child
        :data-testid="`env-option-${e.slug}`"
      >
        <RouterLink
          :to="environmentPath(project.id, e.id)"
          class="flex items-center gap-2"
          :aria-current="e.id === currentId ? 'true' : undefined"
        >
          <Check
            :class="[
              'size-4',
              e.id === currentId ? 'opacity-100' : 'opacity-0',
            ]"
          />
          <span class="flex-1">{{ e.name }}</span>
          <IngestStatus
            :status="statusOf(e)"
            :now="now"
            :keys-to="keysTo"
            compact
          />
        </RouterLink>
      </DropdownMenuItem>
      <DropdownMenuItem as-child>
        <RouterLink
          :to="`/projects/${project.id}`"
          class="text-muted-foreground"
          data-testid="env-new"
          ><Plus />New environment</RouterLink
        >
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      <DropdownMenuItem as-child data-testid="project-settings">
        <RouterLink :to="`/projects/${project.id}`"
          ><Settings />Project settings</RouterLink
        >
      </DropdownMenuItem>
      <DropdownMenuSeparator />
      <DropdownMenuItem v-for="p in others" :key="p.id" as-child>
        <RouterLink
          :to="`/projects/${p.id}`"
          :data-testid="`switch-project-${p.id}`"
          ><FolderKanban />{{ p.name }}</RouterLink
        >
      </DropdownMenuItem>
      <DropdownMenuItem as-child>
        <RouterLink
          to="/projects"
          class="text-muted-foreground"
          data-testid="env-all-projects"
          >All projects</RouterLink
        >
      </DropdownMenuItem>
    </DropdownMenuContent>
  </DropdownMenu>
</template>
