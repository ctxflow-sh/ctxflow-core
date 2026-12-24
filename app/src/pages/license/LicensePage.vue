<script setup lang="ts">
/** License page: the instance license (admins) and the plan of the active organization. */
import { useMutation } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, type Ref } from "vue";
import { toast } from "vue-sonner";
import EdgePage from "@/components/app/EdgePage.vue";
import SettingsSection from "@/components/views/SettingsSection.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import LicensePanel from "@/components/app/LicensePanel.vue";
import OrgPlanPanel from "@/components/app/OrgPlanPanel.vue";
import OrgUsage from "@/components/app/OrgUsage.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useEntitlements } from "@/composables/useEntitlements";
import {
  useCanManageLicense,
  useLicenseStatus,
} from "@/composables/useLicenseStatus";
import { useReloadNotifications } from "@/composables/useNotifications";
import { useUsage } from "@/composables/useUsage";
import { useOrgRole } from "@/composables/useOrgRole";
import { licenseErrorMessage } from "@/lib/license-view";
import {
  activateLicenseMutation,
  pasteLicenseCertMutation,
  refreshOrgCertMutation,
  renewLicenseMutation,
} from "@/generated/api/@tanstack/vue-query.gen";

useTitle("License · ctxflow");

const {
  status,
  error: statusError,
  loading,
  refresh: refreshStatus,
} = useLicenseStatus();
const { entitlements, refresh: refreshEntitlements } = useEntitlements();
const { usage, isFetching: usageFetching, refresh: refreshUsage } = useUsage();
const usageState = computed(() => {
  if (usage.value) return "ready";
  // A disabled query (no active organization) never fetches: it reads as unavailable, not loading.
  return usageFetching.value ? "loading" : "error";
});
const canManage = useCanManageLicense();
const reloadNotifications = useReloadNotifications();
// Org action: the owner of the active organization (what `org-cert/refresh` checks), not an instance admin.
const { can } = useOrgRole();
const canRefreshOrg = computed(() => can({ organization: ["delete"] }));

const featureLabels = computed(() =>
  Object.fromEntries(
    (entitlements.value?.features ?? []).map((f) => [f.name, f.label]),
  ),
);

const busy = ref(false);
const instanceError = ref<string | null>(null);
const orgError = ref<string | null>(null);

const activateMutation = useMutation(activateLicenseMutation());
const certMutation = useMutation(pasteLicenseCertMutation());
const renewMutation = useMutation(renewLicenseMutation());
const orgRefreshMutation = useMutation(refreshOrgCertMutation());

/** Runs a license request, then reloads what the page shows. */
async function run(
  request: () => Promise<unknown>,
  error: Ref<string | null>,
  done: string,
): Promise<void> {
  busy.value = true;
  error.value = null;
  try {
    await request();
    // The usage and the quota notifications depend on the plan (quota, cap, metered): reload them too.
    await Promise.all([
      refreshStatus(),
      refreshEntitlements(),
      refreshUsage(),
      reloadNotifications(),
    ]);
    toast.success(done);
  } catch (e) {
    error.value = licenseErrorMessage(e);
  } finally {
    busy.value = false;
  }
}

const activate = (key: string) =>
  run(
    () => activateMutation.mutateAsync({ body: { key, replace: true } }),
    instanceError,
    "License activated.",
  );
const applyCert = (cert: string) =>
  run(
    () => certMutation.mutateAsync({ body: { cert } }),
    instanceError,
    "Certificate applied.",
  );
const renew = () =>
  run(() => renewMutation.mutateAsync({}), instanceError, "License renewed.");
const refreshOrg = () =>
  run(() => orgRefreshMutation.mutateAsync({}), orgError, "Plan refreshed.");
</script>

<template>
  <EdgePage data-testid="license-page">
    <ViewHeader title="License" />
    <p
      v-if="status && !status.canManage"
      class="border-b border-border px-3.5 py-2 text-sm text-muted-foreground"
      data-testid="license-ask-admin"
    >
      Only an instance administrator can change the plan or the license.
    </p>
    <div
      v-if="canManage && statusError && !status"
      class="flex flex-col items-start gap-3 px-3.5 py-4"
    >
      <Alert status="destructive" data-testid="license-load-error">
        <AlertTitle>Could not load the license</AlertTitle>
        <AlertDescription
          >The license status is not available.</AlertDescription
        >
      </Alert>
      <Button
        variant="outline"
        data-testid="license-load-retry"
        @click="refreshStatus()"
        >Try again</Button
      >
    </div>
    <div
      v-else-if="canManage && loading && !status"
      class="flex flex-col gap-3 px-3.5 py-4"
      data-testid="license-loading"
      role="status"
      aria-label="Loading the license"
    >
      <Skeleton class="h-8 w-full" />
      <Skeleton class="h-24 w-full" />
      <Skeleton class="h-32 w-full" />
    </div>
    <LicensePanel
      v-else-if="status?.canManage"
      :status="status"
      :feature-labels="featureLabels"
      :busy="busy"
      :error="instanceError"
      @activate="activate"
      @apply-cert="applyCert"
      @renew="renew"
    />
    <OrgPlanPanel
      v-if="entitlements?.licenseSource"
      :entitlements="entitlements"
      :can-refresh="canRefreshOrg"
      :busy="busy"
      :error="orgError"
      :usage="usage ?? null"
      :usage-state="usageState"
      @refresh="refreshOrg"
      @retry-usage="refreshUsage()"
    />
    <!-- Without a plan of the organization the page still shows what every member may see: the usage. -->
    <SettingsSection v-else title="Usage">
      <OrgUsage
        :usage="usage ?? null"
        :usage-state="usageState"
        @retry="refreshUsage()"
      />
    </SettingsSection>
  </EdgePage>
</template>
