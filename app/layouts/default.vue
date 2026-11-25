<script setup lang="ts">
import AppSidebar from "@/components/app/AppSidebar.vue";
import ContextBar from "@/components/app/ContextBar.vue";
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar";

const session = useSession();
const { load: loadRole } = useOrgRole();
// Roles are read after hydration and again whenever the active org changes.
onMounted(loadRole);
watch(() => session.value?.session.activeOrganizationId, loadRole);

const shell = useShell();
/** Keys live in the project page until the Keys view arrives (phase 3b). */
const keysTo = computed(() =>
  shell.projectId.value === null
    ? "/projects"
    : `/projects/${shell.projectId.value}`,
);
const barEnvironmentId = computed(() =>
  shell.onEnvironment.value ? shell.environmentId.value : null,
);
</script>

<template>
  <SidebarProvider>
    <AppSidebar :shell="shell" :keys-to="keysTo" />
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
        <slot />
      </div>
    </SidebarInset>
  </SidebarProvider>
</template>
