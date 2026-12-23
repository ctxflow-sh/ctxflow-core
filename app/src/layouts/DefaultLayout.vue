<script setup lang="ts">
import { useQuery } from "@tanstack/vue-query";
import { useEventListener } from "@vueuse/core";
import { computed, onMounted, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import AppSidebar from "@/components/app/AppSidebar.vue";
import ContextBar from "@/components/app/ContextBar.vue";
import LicenseBanner from "@/components/app/LicenseBanner.vue";
import SuccessBar from "@/components/app/SuccessBar.vue";
import VerifyBanner from "@/components/app/VerifyBanner.vue";
import VersionBanner from "@/components/app/VersionBanner.vue";
import RebuildBanner from "@/components/app/RebuildBanner.vue";
import VolumeBanner from "@/components/app/VolumeBanner.vue";
import { SidebarInset, SidebarProvider } from "@/components/ui/sidebar";
import {
  useCanManageLicense,
  useLicenseStatus,
} from "@/composables/useLicenseStatus";
import { useOrgRole } from "@/composables/useOrgRole";
import { useSession } from "@/composables/useSession";
import { useUsage } from "@/composables/useUsage";
import { useVerifyWatcher } from "@/composables/useVerifyWatcher";
import { useVersionNotice } from "@/composables/useVersionNotice";
import { useShell } from "@/composables/useShell";
import { currentNotice } from "@/lib/notice";
import { formatEpochDay, type LicenseBannerKind } from "@/lib/license-view";
import { environmentKeysPath } from "@/lib/nav";
import { GRACE_SECONDS } from "#shared/license";
import type { QuotaUsage } from "@/lib/quota-usage";

import { getRebuildStatusOptions } from "@/generated/api/@tanstack/vue-query.gen";

/** Moves focus to the main region (an in-page anchor alone would not move it with a client router). */
function focusMain(): void {
  document.getElementById("main-content")?.focus();
}

const session = useSession();
const router = useRouter();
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

// Month usage for the volume banner: read again when the organization changes, when the window
// regains focus and every few minutes. It is not read on every route change. Failing to read it
// just hides the banner.
const { usage, orgId: usageOrgId, refresh: refreshUsage } = useUsage();
useEventListener("focus", () => void refreshUsage());
/** The usage the banner shows: only when a quota is set (the banner hides itself below it). */
const volume = computed<QuotaUsage | null>(() => {
  const u = usage.value;
  return u?.quota == null ? null : { ...u, quota: u.quota };
});
// Chains being rebuilt after an upgrade: read for instance admins only (the call is refused to
// anyone else), and polled only while some are pending, so the banner goes away by itself.
const REBUILD_REFRESH_MS = 30_000;
const { data: rebuild } = useQuery({
  ...getRebuildStatusOptions(),
  enabled: canManageLicense,
  refetchInterval: (query) =>
    (query.state.data?.pending ?? 0) > 0 ? REBUILD_REFRESH_MS : false,
});
/** The rebuild the banner shows: only while chains are pending. */
const pendingRebuild = computed(() =>
  canManageLicense.value && (rebuild.value?.pending ?? 0) > 0
    ? (rebuild.value ?? null)
    : null,
);
// A newer, unsupported or vulnerable version of the server: told to instance admins only.
const version = useVersionNotice(canManageLicense);
/** A high or critical vulnerability goes above every other banner; any other notice goes after them. */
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
      <VerifyBanner
        v-if="session?.user.emailVerified === false && !currentNotice"
        :email="session.user.email"
      />
      <LicenseBanner
        v-if="licenseNotice"
        :kind="licenseNotice.kind"
        :date="licenseNotice.date"
        @action="router.push('/license')"
      />
      <RebuildBanner
        v-if="pendingRebuild"
        :pending="pendingRebuild.pending"
        :capped="pendingRebuild.capped"
      />
      <VolumeBanner
        v-if="volume !== null"
        :usage="volume"
        :org-id="usageOrgId ?? null"
        @action="router.push('/license')"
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
