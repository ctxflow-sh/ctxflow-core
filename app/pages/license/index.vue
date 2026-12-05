<script setup lang="ts">
/** License page: the instance license (admins) and the plan of the active organization. */
import { toast } from "vue-sonner";
import LicensePanel from "@/components/app/LicensePanel.vue";
import OrgPlanPanel from "@/components/app/OrgPlanPanel.vue";
import { licenseErrorMessage } from "@/lib/license-view";
import type { LicenseStatus } from "#shared/license";

useHead({ title: "License · ctxflow" });

const { status, refresh: refreshStatus } = useLicenseStatus();
const { entitlements, refresh: refreshEntitlements } = useEntitlements();
const canManage = useCanManageLicense();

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
    <LicensePanel
      v-if="status && canManage"
      :status="status"
      :feature-labels="featureLabels"
      :can-manage="canManage"
      :busy="busy"
      :error="instanceError"
      @activate="activate"
      @apply-cert="applyCert"
      @renew="renew"
    />
    <OrgPlanPanel
      v-if="entitlements"
      :entitlements="entitlements"
      :can-refresh="canManage"
      :busy="busy"
      :error="orgError"
      @refresh="refreshOrg"
    />
  </div>
</template>
