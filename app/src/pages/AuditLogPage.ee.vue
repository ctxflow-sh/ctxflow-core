<!-- SPDX-License-Identifier: LicenseRef-ctxflow-SUL -->
<script setup lang="ts">
/** Who changed what in the organization and its projects, for owners and admins. */
import { keepPreviousData, useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { Download } from "@lucide/vue";
import { computed, ref, watch } from "vue";
import { useRouter } from "vue-router";
import EdgePage from "@/components/app/EdgePage.vue";
import FeatureGate from "@/components/app/FeatureGate.vue";
import AuditDetail from "@/components/audit/AuditDetail.ee.vue";
import AuditFilterBar from "@/components/audit/AuditFilterBar.ee.vue";
import AuditTable from "@/components/audit/AuditTable.ee.vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import SplitView from "@/components/views/SplitView.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useAuditFilters } from "@/composables/useAuditFilters.ee";
import { useEntitlements } from "@/composables/useEntitlements";
import { useFullOrganization } from "@/composables/useFullOrganization";
import { useKeysetPager } from "@/composables/useKeysetPager";
import { useCanManageLicense } from "@/composables/useLicenseStatus";
import { useOrgRole } from "@/composables/useOrgRole";
import { listAuditEventsOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type { AuditEvent } from "@/generated/api/types.gen";
import { errorCode } from "@/lib/errors";

useTitle("Audit log · ctxflow");

const router = useRouter();
const { role, can } = useOrgRole();
const allowed = computed(() => can({ auditLog: ["read"] }));
const filters = useAuditFilters();
const pager = useKeysetPager();
const canManageLicense = useCanManageLicense();
const { getLimit } = useEntitlements();
const retentionDays = computed(() => getLimit("audit.retention_days"));

// Other filters are another list: it starts at its newest page.
watch(filters.query, () => pager.reset());

const list = useQuery(
  computed(() => ({
    ...listAuditEventsOptions({
      query: { ...filters.query.value, cursor: pager.cursor.value },
    }),
    enabled: allowed.value && !filters.inverted.value,
    placeholderData: keepPreviousData,
  })),
);
const events = computed(() => list.data.value?.items ?? []);
const next = computed(() => list.data.value?.nextCursor ?? null);
const notLicensed = computed(
  () => errorCode(list.error.value) === "feature_not_licensed",
);

const organization = useFullOrganization();
const roleOf = computed(
  () =>
    new Map(
      (organization.data.value?.members ?? []).map((m) => [m.userId, m.role]),
    ),
);
function who(event: AuditEvent): { name: string; note: string } {
  const { kind, id, label } = event.actor;
  if (kind === "system") return { name: "ctxflow", note: "system" };
  const name = label ?? id ?? "unknown";
  if (kind === "service_key") return { name, note: "service key" };
  return { name, note: roleOf.value.get(id ?? "") ?? "" };
}

const openId = ref<string | null>(null);
const opened = computed(
  () => events.value.find((e) => e.id === openId.value) ?? null,
);

const emptyTitle = computed(() =>
  filters.period.value.id === "custom"
    ? "No changes in this period"
    : `No changes in the last ${filters.period.value.name}`,
);

function older(): void {
  if (next.value !== null) pager.older(next.value);
}
</script>

<template>
  <EdgePage workspace class="min-w-0" data-testid="audit-page">
    <ViewHeader title="Audit log">
      <Button
        v-if="allowed && !notLicensed && !filters.inverted.value"
        as-child
        variant="outline"
        size="sm"
      >
        <a :href="filters.exportHref.value" download data-testid="audit-export"
          ><Download aria-hidden="true" />Export CSV</a
        >
      </Button>
    </ViewHeader>

    <PanelEmpty v-if="role !== null && !allowed" data-testid="audit-forbidden">
      Only owners and admins can see the audit log.
    </PanelEmpty>
    <div v-else-if="notLicensed" class="p-4">
      <FeatureGate
        :error="list.error.value"
        :feature-labels="{ audit_log: 'Audit log' }"
        :can-manage="canManageLicense"
        @open="router.push('/license')"
      />
    </div>
    <template v-else>
      <AuditFilterBar :filters="filters" />
      <p
        v-if="filters.inverted.value"
        role="alert"
        class="px-3.5 py-2 text-sm text-destructive"
        data-testid="audit-filter-range-error"
      >
        The From date is after the To date.
      </p>
      <SplitView
        v-else
        :open="opened !== null"
        storage-key="ctxflow.audit-split"
        label="Change"
        close-testid="audit-detail-close"
        back-testid="audit-detail-back"
        detail-testid="audit-detail"
        @close="openId = null"
      >
        <template #detail-header>
          <span class="font-semibold">Change</span>
        </template>
        <template #detail>
          <AuditDetail v-if="opened" :event="opened" :who="who(opened)" />
        </template>
        <template #list>
          <div class="flex min-h-full flex-col">
            <Alert
              v-if="list.error.value !== null"
              variant="destructive"
              class="m-4 w-auto"
              data-testid="audit-error"
            >
              <AlertTitle>The audit log did not load</AlertTitle>
              <AlertDescription class="space-y-3">
                <p>The server did not answer the read of the audit log.</p>
                <Button
                  variant="outline"
                  size="sm"
                  data-testid="audit-retry"
                  @click="list.refetch()"
                  >Retry</Button
                >
              </AlertDescription>
            </Alert>
            <div
              v-else-if="list.data.value === undefined"
              class="flex flex-col gap-3 p-3.5"
              aria-busy="true"
              data-testid="audit-loading"
            >
              <span class="sr-only">Loading…</span>
              <Skeleton v-for="n in 6" :key="n" class="h-4 w-full" />
            </div>
            <PanelEmpty
              v-else-if="events.length === 0 && !pager.hasNewer.value"
              variant="centered"
              data-testid="audit-empty"
            >
              <h3 class="text-base font-semibold">{{ emptyTitle }}</h3>
              <p class="mt-1 text-sm text-muted-foreground">
                Changes to members, API keys and settings show up here as soon
                as someone makes them. Try a longer period or clear the filters.
              </p>
              <Button
                variant="secondary"
                class="mt-3.5"
                data-testid="audit-clear"
                @click="filters.clear()"
                >Clear filters</Button
              >
            </PanelEmpty>
            <AuditTable
              v-else
              :events="events"
              :open="openId"
              :who="who"
              :aria-busy="list.isPlaceholderData.value"
              @open="(id) => (openId = id)"
            />
            <nav
              v-if="list.data.value !== undefined"
              class="sticky bottom-0 z-20 mt-auto flex items-center justify-between gap-2 border-t border-border bg-background px-2.5 py-2"
              aria-label="Pages"
            >
              <span class="text-xs text-muted-foreground">{{
                retentionDays === null ? "" : `Kept for ${retentionDays} days`
              }}</span>
              <div class="flex gap-1.5">
                <Button
                  variant="outline"
                  size="sm"
                  data-testid="audit-newer"
                  :disabled="
                    !pager.hasNewer.value || list.isPlaceholderData.value
                  "
                  @click="pager.newer()"
                  >Newer</Button
                >
                <Button
                  variant="outline"
                  size="sm"
                  data-testid="audit-older"
                  :disabled="next === null || list.isPlaceholderData.value"
                  @click="older"
                  >Older</Button
                >
              </div>
            </nav>
          </div>
        </template>
      </SplitView>
    </template>
  </EdgePage>
</template>
