<script setup lang="ts">
import AppSidebar from "@/components/app/AppSidebar.vue";
import ContextBar from "@/components/app/ContextBar.vue";
import VolumeBanner from "@/components/app/VolumeBanner.vue";
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar";
import type { VolumeUsage } from "@/lib/account-data";
import { environmentPath } from "@/lib/nav";
import type { Usage } from "#shared/limits";

const session = useSession();
const { load: loadRole } = useOrgRole();
// Roles are read after hydration and again whenever the active org changes.
onMounted(loadRole);
watch(() => session.value?.session.activeOrganizationId, loadRole);

const shell = useShell();

// Month usage for the volume banner: read on the client (it needs the active organization), again
// when the organization or the page changes. Failing to read it just hides the banner.
const { data: usage, refresh: refreshUsage } = useFetch<Usage>("/api/usage", {
  key: "org-usage",
  server: false,
  lazy: true,
});
const route = useRoute();
watch(
  () => [session.value?.session.activeOrganizationId, route.path],
  () => void refreshUsage(),
);
/** The usage the banner shows: only when a quota is set (the banner hides itself below it). */
const volume = computed<VolumeUsage | null>(() => {
  const u = usage.value;
  return u?.quota == null ? null : { ...u, quota: u.quota };
});
/** The Keys view of the environment on screen (or the last one), else the projects. */
const keysTo = computed(() =>
  shell.projectId.value === null || shell.environmentId.value === null
    ? "/projects"
    : environmentPath(shell.projectId.value, shell.environmentId.value, "keys"),
);
const barEnvironmentId = computed(() =>
  shell.onEnvironment.value ? shell.environmentId.value : null,
);
</script>

<template>
  <SidebarProvider>
    <AppSidebar :shell="shell" />
    <!-- SidebarInset is the page <main>: no nested main. -->
    <SidebarInset class="min-w-0">
      <ContextBar
        :organization="shell.organization.value?.name ?? null"
        :project="shell.project.value ?? null"
        :projects="shell.projects.value ?? []"
        :environments="shell.environments.value ?? []"
        :environment-id="barEnvironmentId"
        :status="shell.status.value"
        :now="shell.now.value"
        :keys-to="keysTo"
        @refresh-environments="shell.refreshEnvironments()"
      />
      <div data-testid="app-shell" class="min-w-0 flex-1 p-4 sm:p-8">
        <VolumeBanner v-if="volume !== null" :usage="volume" class="mb-6" />
        <slot />
      </div>
    </SidebarInset>
  </SidebarProvider>
</template>
