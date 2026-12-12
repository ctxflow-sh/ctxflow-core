<script setup lang="ts">
/** License page: the instance license (admins) and the plan of the active organization. */
import { toast } from "vue-sonner";
import LicensePanel from "@/components/app/LicensePanel.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import OrgPlanPanel from "@/components/app/OrgPlanPanel.vue";
import { licenseErrorMessage } from "@/lib/license-view";
import type { LicenseStatus } from "#shared/license";

useHead({ title: "License · ctxflow" });

const {
  status,
  error: statusError,
  loading,
  refresh: refreshStatus,
} = useLicenseStatus();
const { entitlements, refresh: refreshEntitlements } = useEntitlements();
const canManage = useCanManageLicense();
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
    await Promise.all([refreshStatus(), refreshEntitlements()]);
    toast.success(done);
  } catch (e) {
    error.value = licenseErrorMessage(e);
  } finally {
    busy.value = false;
  }
}

const post = (path: string, body?: Record<string, string>) =>
  $fetch<LicenseStatus>(path, { method: "POST", body });

const activate = (key: string) =>
  run(
    () => post("/api/license/activate", { key }),
    instanceError,
    "License activated.",
  );
const applyCert = (cert: string) =>
  run(
    () => post("/api/license/cert", { cert }),
    instanceError,
    "Certificate applied.",
  );
const renew = () =>
  run(() => post("/api/license/renew"), instanceError, "License renewed.");
const refreshOrg = () =>
  run(() => post("/api/license/org-cert/refresh"), orgError, "Plan refreshed.");
</script>

<template>
  <div class="flex flex-col gap-12" data-testid="license-page">
    <div
      v-if="canManage && statusError && !status"
      class="mx-auto flex w-full max-w-3xl flex-col items-start gap-3"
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
      class="mx-auto flex w-full max-w-3xl flex-col gap-4"
      data-testid="license-loading"
      role="status"
      aria-label="Loading the license"
    >
      <Skeleton class="h-10 w-64" />
      <Skeleton class="h-32 w-full" />
      <Skeleton class="h-48 w-full" />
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
      @refresh="refreshOrg"
    />
  </div>
</template>
