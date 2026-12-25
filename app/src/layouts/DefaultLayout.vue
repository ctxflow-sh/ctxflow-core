<script setup lang="ts">
import { useEventListener } from "@vueuse/core";
import { computed, onMounted, watch } from "vue";
import AppSidebar from "@/components/app/AppSidebar.vue";
import BlockingBanner from "@/components/app/BlockingBanner.vue";
import ContextBar from "@/components/app/ContextBar.vue";
import SuccessBar from "@/components/app/SuccessBar.vue";
import VersionBanner from "@/components/app/VersionBanner.vue";
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar";
import {
  useListsFollowSummary,
  useNotificationSummary,
  useRebuildRefresh,
} from "@/composables/useNotifications";
import { useCanManageLicense } from "@/composables/useLicenseStatus";
import { useOrgRole } from "@/composables/useOrgRole";
import { useSession } from "@/composables/useSession";
import { useVerifyWatcher } from "@/composables/useVerifyWatcher";
import { useVersionNotice } from "@/composables/useVersionNotice";
import { useShell } from "@/composables/useShell";
import { environmentKeysPath } from "@/lib/nav";

/** Moves focus to the main region (an in-page anchor alone would not move it with a client router). */
function focusMain(): void {
  document.getElementById("main-content")?.focus();
}

const session = useSession();
const { load: loadRole, role } = useOrgRole();
/** The role in the active organization; none when there is no active organization. */
async function readRole(): Promise<void> {
  if (session.value?.session.activeOrganizationId == null) role.value = null;
  else await loadRole();
}
// Roles are read once the shell is up and again whenever the active org changes.
onMounted(readRole);
watch(() => session.value?.session.activeOrganizationId, readRole);

const shell = useShell();
// The chain verification in progress is followed from here, so its end is told on any page.
useVerifyWatcher();

// The blocking notification of the banner slot: read again every few minutes (the composable) and when the window
// regains focus.
const { summary, refresh: refreshSummary } = useNotificationSummary();
useEventListener("focus", refreshSummary);
useListsFollowSummary(summary);
useRebuildRefresh();
// A newer, unsupported or vulnerable version of the server: told to instance admins only.
const version = useVersionNotice(useCanManageLicense());
/** A high or critical vulnerability goes above the blocking notification; any other notice goes after it. */
const versionIsUrgent = computed(() => version.value?.tone === "destructive");
/** The Keys section of the settings of the environment on screen (or the last one), else the projects. */
const keysTo = computed(() =>
  shell.projectId.value === null || shell.environmentId.value === null
    ? "/projects"
    : environmentKeysPath(shell.projectId.value, shell.environmentId.value),
);
const barEnvironmentId = computed(() =>
  shell.onEnvironment.value ? shell.environmentId.value : null,
);
</script>
<template>
  <SidebarProvider>
    <a
      href="#main-content"
      class="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-background focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-foreground focus:ring-2 focus:ring-ring focus:outline-none"
      data-testid="skip-link"
      @click.prevent="focusMain"
      >Skip to content</a
    >
    <AppSidebar :shell="shell" />
    <!-- SidebarInset is the page <main> (skip-link target): no nested main. -->
    <SidebarInset
      id="main-content"
      tabindex="-1"
      class="min-w-0 outline-none lg:h-svh lg:overflow-hidden"
    >
      <SuccessBar />
      <ContextBar
        :organization="shell.organization.value?.name ?? null"
        :project="shell.onProject.value ? (shell.project.value ?? null) : null"
        :projects="shell.projects.value ?? []"
        :environments="shell.environments.value ?? []"
        :environment-id="barEnvironmentId"
        :status="shell.status.value"
        :now="shell.now.value"
        :keys-to="keysTo"
        @refresh-environments="shell.refreshEnvironments()"
      />
      <VersionBanner v-if="version && versionIsUrgent" :notice="version" />
      <BlockingBanner
        v-if="summary?.banner"
        :item="summary.banner"
        :more="summary.more"
      />
      <VersionBanner v-if="version && !versionIsUrgent" :notice="version" />
      <!--
        Below lg the page scrolls with the window. From lg the main area is height-locked (h-svh)
        and the page root (EdgePage) fills this region and scrolls inside it.
      -->
      <div
        data-testid="app-shell"
        class="flex min-h-0 min-w-0 flex-1 flex-col lg:overflow-auto"
      >
        <slot />
      </div>
    </SidebarInset>
  </SidebarProvider>
</template>
