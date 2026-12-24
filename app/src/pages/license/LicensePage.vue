<script setup lang="ts">
/** License page: the instance license (admins) and the plan of the active organization. */
import { useMutation } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, type Ref } from "vue";
import { toast } from "vue-sonner";
import EdgePage from "@/components/app/EdgePage.vue";
import SettingsRow from "@/components/views/SettingsRow.vue";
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
import { useSession } from "@/composables/useSession";
import { useUsage } from "@/composables/useUsage";
import { useOrgRole } from "@/composables/useOrgRole";
import { errorReason } from "@/lib/errors";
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
const {
  entitlements,
  pending: entitlementsPending,
  fetching: entitlementsFetching,
  refresh: refreshEntitlements,
} = useEntitlements();
const { usage, isFetching: usageFetching, refresh: refreshUsage } = useUsage();
const session = useSession();
const organizationId = computed(
  () => session.value?.session.activeOrganizationId ?? null,
);
const usageState = computed(() => {
  // Without an active organization there is no usage to ask for.
  if (organizationId.value === null) return "no-organization";
  if (usage.value) return "ready";
  return usageFetching.value ? "loading" : "error";
});
const canManage = useCanManageLicense();
const reloadNotifications = useReloadNotifications();
// Org action: the owner of the active organization (what `org-cert/refresh` checks), not an instance admin.
const { can, role } = useOrgRole();
const canRefreshOrg = computed(() => can({ organization: ["delete"] }));
/**
 * Who can act, for a user who can change nothing on this page: not an instance admin, and no plan action (the owner of
 * an organization with a plan has them). Null for everybody else, and until it is known.
 */
const askLine = computed(() => {
  if (status.value?.canManage !== false || entitlementsPending.value) {
    return null;
  }
  const admin = "Only an instance administrator can change the license.";
  if (organizationId.value === null) return admin;
  // Without the plan, nobody knows yet who can change what.
  if (!entitlements.value) return null;
  if (role.value === null || canRefreshOrg.value) return null;
  // The license of the instance covers every organization: its owner manages no plan of it.
  return entitlements.value.license?.scope === "instance"
    ? admin
    : "Ask the organization owner to change the plan.";
});

const featureLabels = computed(() =>
  Object.fromEntries(
    (entitlements.value?.features ?? []).map((f) => [f.name, f.label]),
  ),
);

const busy = ref(false);
const instanceError = ref<string | null>(null);
const orgError = ref<string | null>(null);
const certApplied = ref(0);
/** The pasted certificate the server refused to apply without a confirmation. */
const certToReplace = ref<string | null>(null);

const activateMutation = useMutation(activateLicenseMutation());
const certMutation = useMutation(pasteLicenseCertMutation());
const renewMutation = useMutation(renewLicenseMutation());
const orgRefreshMutation = useMutation(refreshOrgCertMutation());

/** Runs a license request, then reloads what the page shows. */
async function run(
  request: () => Promise<unknown>,
  error: Ref<string | null>,
  done: string,
  onReplaceRequired?: () => Promise<void>,
): Promise<void> {
  certToReplace.value = null;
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
    if (onReplaceRequired && errorReason(e) === "replace_required") {
      await onReplaceRequired();
    } else {
      error.value = licenseErrorMessage(e);
    }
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
const applyCert = (cert: string, replace: boolean) =>
  run(
    async () => {
      await certMutation.mutateAsync({ body: { cert, replace } });
      certApplied.value += 1;
    },
    instanceError,
    "Certificate applied.",
    // Another license is installed, maybe since the page loaded: show the one there is now, then ask.
    async () => {
      await refreshStatus();
      certToReplace.value = cert;
    },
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
      v-if="askLine"
      class="border-b border-border px-3.5 py-2 text-sm text-muted-foreground"
      data-testid="license-ask-admin"
    >
      {{ askLine }}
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
      :cert-applied="certApplied"
      :cert-to-replace="certToReplace"
      @keep-license="certToReplace = null"
      @activate="activate"
      @apply-cert="applyCert"
      @renew="renew"
    />
    <!-- Which of the two comes is known once the entitlements are: neither shows before, so nothing jumps. -->
    <div
      v-if="organizationId !== null && entitlementsPending"
      class="flex flex-col gap-3 px-3.5 py-4"
      role="status"
      aria-label="Loading the plan"
    >
      <Skeleton class="h-24 w-full" />
    </div>
    <OrgPlanPanel
      v-else-if="organizationId !== null && entitlements"
      :entitlements="entitlements"
      :can-refresh="canRefreshOrg"
      :busy="busy"
      :error="orgError"
      :usage="usage ?? null"
      :usage-state="usageState"
      @refresh="refreshOrg"
      @retry-usage="refreshUsage()"
    />
    <!-- Without an organization, or when its plan could not be read, the page still shows the usage section. -->
    <template v-else>
      <SettingsSection v-if="organizationId !== null" title="Organization plan">
        <SettingsRow label="Plan">
          <Skeleton v-if="entitlementsFetching" class="h-4 w-48" />
          <p v-else class="text-sm text-muted-foreground">
            The plan is not available.
            <button
              type="button"
              class="text-primary underline-offset-4 hover:underline"
              data-testid="org-plan-retry"
              @click="refreshEntitlements()"
            >
              Try again
            </button>
          </p>
        </SettingsRow>
      </SettingsSection>
      <SettingsSection title="Usage">
        <OrgUsage
          :usage="usage ?? null"
          :usage-state="usageState"
          @retry="refreshUsage()"
        />
      </SettingsSection>
    </template>
  </EdgePage>
</template>
