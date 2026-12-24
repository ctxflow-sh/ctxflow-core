<script setup lang="ts">
/**
 * Top bar of the shell: "Org / Project / Environment ▾ · ● state · time", with a target for the
 * range control of the page on the right (`#context-range`; a page teleports its control there)
 * and one for the title of a page after the path (`#context-title`).
 * Under 640 px the bar keeps the environment and a short status. On organization pages it shows
 * the organization only.
 */
import EnvSwitcher from "@/components/app/EnvSwitcher.vue";
import IngestStatus from "@/components/app/IngestStatus.vue";
import LoadingBar from "@/components/app/LoadingBar.vue";
import NotificationBell from "@/components/app/NotificationBell.vue";
import ThemeToggle from "@/components/app/ThemeToggle.vue";
import { SidebarTrigger } from "@/components/ui/sidebar";
import type {
  EnvironmentsRowBody as EnvironmentRow,
  EnvironmentsStatusBody as EnvironmentStatus,
} from "@/generated/api/types.gen";

defineProps<{
  organization: string | null;
  /** The project of the page (environment and project pages); null elsewhere. */
  project: { id: string; name: string } | null;
  projects: readonly { id: string; name: string }[];
  environments: readonly EnvironmentRow[];
  /** The environment on screen; null on organization pages. */
  environmentId: string | null;
  status: EnvironmentStatus | null;
  now: number | null;
  keysTo: string;
}>();
defineEmits<{ "refresh-environments": [] }>();
</script>

<template>
  <header
    class="sticky top-0 z-10 flex h-12 shrink-0 items-center gap-2 border-b border-border bg-background/90 px-2 backdrop-blur sm:px-3"
    data-testid="context-bar"
  >
    <SidebarTrigger data-testid="sidebar-trigger" />
    <nav
      aria-label="Context"
      class="flex min-w-0 shrink items-center gap-1 overflow-hidden text-sm"
      data-testid="context-path"
    >
      <span
        v-if="organization && environmentId !== null"
        class="hidden min-w-0 items-center gap-1 text-muted-foreground xl:flex"
      >
        <span class="truncate" data-testid="context-org">{{
          organization
        }}</span>
        <span class="text-muted-foreground/60">/</span>
      </span>
      <span
        v-else-if="organization"
        :class="[
          'truncate',
          project === null ? 'font-medium' : 'text-muted-foreground',
        ]"
        data-testid="context-org"
        >{{ organization }}</span
      >
      <template v-if="environmentId === null && project">
        <span class="text-muted-foreground/60">/</span>
        <span class="truncate font-medium" data-testid="context-project">{{
          project.name
        }}</span>
      </template>
      <template v-else-if="environmentId !== null && project">
        <span
          class="hidden min-w-[6ch] shrink-[2] items-center gap-1 text-muted-foreground md:flex"
        >
          <span class="truncate" data-testid="context-project">{{
            project.name
          }}</span>
          <span class="text-muted-foreground/60">/</span>
        </span>
        <EnvSwitcher
          :project="project"
          :projects="projects"
          :environments="environments"
          :current-id="environmentId"
          :live-status="status"
          :now="now"
          variant="bar"
          @open="$emit('refresh-environments')"
        />
        <template v-if="status">
          <span class="text-muted-foreground/60" aria-hidden="true">·</span>
          <span class="hidden shrink-0 whitespace-nowrap xl:contents">
            <IngestStatus :status="status" :now="now" :keys-to="keysTo" live />
          </span>
          <span class="contents xl:hidden">
            <IngestStatus
              :status="status"
              :now="now"
              :keys-to="keysTo"
              class="shrink-0"
              compact
              live
            />
          </span>
        </template>
      </template>
    </nav>
    <div id="context-title" class="contents" data-testid="context-title" />
    <div class="flex-1" />
    <div id="context-range" class="contents" data-testid="context-range" />
    <NotificationBell />
    <ThemeToggle class="hidden sm:inline-flex" />
    <LoadingBar />
  </header>
</template>
