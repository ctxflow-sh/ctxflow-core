<script setup lang="ts">
/** Records read by the tools of an environment, by data source. */

import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { watch } from "vue";
import { useKeysetPager } from "@/composables/useKeysetPager";
import { usePagedDataView } from "@/composables/usePagedDataView";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { useViewLoading } from "@/composables/useViewLoading";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useTitle } from "@vueuse/core";
import type { RecordsRead, RecordVersionsPage } from "#shared/data-views";
import RecordVersionsTable from "@/components/views/RecordVersionsTable.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import RecordsBySource from "@/components/views/RecordsBySource.vue";
import WindowNote from "@/components/views/WindowNote.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import { Badge } from "@/components/ui/badge";
import { orpc } from "@/lib/orpc";
import { rangeText } from "@/lib/range";

const env = useEnvironmentView();
useTitle(() => `Records · ${env.environmentName.value} · ctxflow`);

const reads = useViewReads("Records", env);
const {
  data: records,
  error,
  refresh,
  pager,
  older,
} = usePagedDataView<RecordsRead>(reads, env, (input) =>
  orpc.envReads.data.records.queryOptions({ input }),
);

// The records one by one need a window: the range, at most the last 30 days.
const versionsPager = useKeysetPager();
const {
  data: versions,
  error: versionsError,
  refresh: refreshVersions,
} = useWindowRead<RecordVersionsPage>(reads, {
  query: () =>
    orpc.envReads.data.recordVersions.queryOptions({
      input: {
        environmentId: env.environmentId,
        ...env.callWindow.value,
        cursor: versionsPager.cursor.value,
      },
    }),
});
watch(env.rangeKey, () => {
  if (!env.restoring.value) versionsPager.reset();
});
reads.restorePoint(versionsPager.snapshot, versionsPager.restore);
const loading = useViewLoading(reads);
env.refreshWhenReady(refreshVersions);
async function retry(): Promise<void> {
  await Promise.all([refresh(), refreshVersions()]);
}
function olderVersions(): void {
  const next = versions.value?.nextCursor;
  if (next) versionsPager.older(next);
}
</script>

<template>
  <EnvironmentBoundary :env="env">
    <div class="flex min-h-0 flex-1 flex-col lg:overflow-hidden" data-page-edge>
      <RangePicker
        :preset="env.rangePreset.value"
        :range="env.range.value"
        v-bind="loading.picker.value"
        @select="env.setRange"
        @apply="env.setCustomRange"
      />
      <ViewHeader title="Records" />
      <WindowNote :note="env.callWindowNote.value" class="mx-3 mt-3" />
      <EnvironmentGate
        :state="env.state.value"
        :loading="loading"
        :caps="env.caps.value"
        :keys-href="env.keysHref"
        :keys="env.keys.value"
        @check="env.recheck"
      >
        <ViewError
          v-if="error || versionsError"
          class="m-3"
          what="the records"
          @retry="retry"
        />
        <ListSkeleton
          v-else-if="loading.skeleton.value && !records"
          class="p-3"
        />
        <BusyRegion
          v-else
          class="flex min-h-0 flex-1 flex-col"
          v-bind="loading.region.value"
        >
          <div
            class="grid min-h-0 flex-1 lg:grid-cols-[minmax(0,4fr)_minmax(0,8fr)]"
          >
            <div
              class="flex min-w-0 flex-col border-border lg:min-h-0 lg:border-r"
            >
              <RecordsBySource
                v-if="records"
                :data="records"
                :has-newer="pager.hasNewer.value"
                :busy="loading.busy.value"
                @newer="pager.newer"
                @older="older"
              />
            </div>
            <div
              class="flex min-w-0 flex-col border-t border-border lg:min-h-0 lg:border-t-0"
            >
              <template v-if="versions">
                <Panel scroll>
                  <template #header>
                    <PanelHeader title="Per record">
                      <Badge
                        variant="outline"
                        class="text-muted-foreground"
                        data-testid="record-versions-window"
                        >{{
                          rangeText(versions.window.from, versions.window.to)
                        }}</Badge
                      >
                    </PanelHeader>
                  </template>
                  <RecordVersionsTable
                    v-if="
                      versions.items.length > 0 || versionsPager.hasNewer.value
                    "
                    :page="versions"
                  />
                  <p
                    v-else
                    class="m-3 rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
                    data-testid="record-versions-empty"
                  >
                    No records in the window.
                  </p>
                </Panel>
                <PaginationBar
                  v-if="
                    versions.nextCursor !== null || versionsPager.hasNewer.value
                  "
                  class="shrink-0 border-t border-border bg-sidebar px-3 pt-2! pb-2"
                  :busy="loading.busy.value"
                  :shown="versions.items.length"
                  :has-newer="versionsPager.hasNewer.value"
                  :has-older="versions.nextCursor !== null"
                  noun="records"
                  order="latest activity first"
                  @newer="versionsPager.newer"
                  @older="olderVersions"
                />
              </template>
            </div>
          </div>
        </BusyRegion>
      </EnvironmentGate>
    </div>
  </EnvironmentBoundary>
</template>
