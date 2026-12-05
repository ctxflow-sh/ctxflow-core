<script setup lang="ts">
import AppSidebar from "@/components/app/AppSidebar.vue";
import ContextBar from "@/components/app/ContextBar.vue";
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar";
import LicenseBanner from "@/components/app/LicenseBanner.vue";
import { formatEpochDay, type LicenseBannerKind } from "@/lib/license-view";
import { environmentPath } from "@/lib/nav";
import { GRACE_SECONDS } from "#shared/license";

const session = useSession();
const { load: loadRole } = useOrgRole();
// Roles are read after hydration and again whenever the active org changes.
onMounted(loadRole);
watch(() => session.value?.session.activeOrganizationId, loadRole);

const shell = useShell();

// The license notice is for instance admins only, and not on the license page (it has its own).
const { status: license } = useLicenseStatus();
const canManageLicense = useCanManageLicense();
const route = useRoute();
const licenseNotice = computed<{
  kind: LicenseBannerKind;
  date: string;
} | null>(() => {
  const s = license.value;
  if (!canManageLicense.value || !s || route.path.startsWith("/license")) {
    return null;
  }
  if (s.state === "active" && s.subEndWarning && s.subEnd !== null) {
    return { kind: "sub_end", date: formatEpochDay(s.subEnd) };
  }
  if ((s.state === "grace" || s.state === "expired") && s.exp !== null) {
    return {
      kind: s.state,
      date: formatEpochDay(s.exp + GRACE_SECONDS),
    };
  }
  return null;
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
      <LicenseBanner
        v-if="licenseNotice"
        :kind="licenseNotice.kind"
        :date="licenseNotice.date"
        @action="navigateTo('/license')"
      />
      <div data-testid="app-shell" class="min-w-0 flex-1 p-4 sm:p-8">
        <slot />
      </div>
    </SidebarInset>
  </SidebarProvider>
</template>
