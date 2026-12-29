<script setup lang="ts">
/** Records read by the tools of an environment, by data source. */

import EnvironmentViewPage from "@/components/views/EnvironmentViewPage.vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import { useKeysetPager } from "@/composables/useKeysetPager";
import { usePagerRange } from "@/composables/usePagerRange";
import { usePagedDataView } from "@/composables/usePagedDataView";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { useViewLoading } from "@/composables/useViewLoading";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useTitle } from "@vueuse/core";
import RecordVersionsTable from "@/components/views/RecordVersionsTable.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import RecordsBySource from "@/components/views/RecordsBySource.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import {
  getRecordsReadOptions,
  listRecordVersionsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";

const env = useEnvironmentView();
useTitle(() => `Records · ${env.environmentName.value} · ctxflow`);

const reads = useViewReads("Records", env);
const {
  data: records,
  error,
  refresh,
  pager,
  older,
} = usePagedDataView(reads, env, (input) =>
  getRecordsReadOptions({
    path: { environmentId: input.environmentId },
    query: { from: input.from, to: input.to, cursor: input.cursor },
  }),
);

// The records one by one need a window: the range, at most the last 30 days.
const versionsPager = useKeysetPager();
const {
  data: versions,
  error: versionsError,
  refresh: refreshVersions,
} = useWindowRead(reads, {
  query: () =>
    listRecordVersionsOptions({
      path: { environmentId: env.environmentId },
      query: { cursor: versionsPager.cursor.value, ...env.callWindow.value },
    }),
});
usePagerRange(reads, versionsPager);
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
  <EnvironmentViewPage
    :env="env"
    :loading="loading"
    title="Records"
    :note="env.callWindowNote.value"
  >
    <ViewError
      v-if="error || versionsError"
      class="m-3"
      what="the records"
      @retry="retry"
    />
    <ListSkeleton v-else-if="loading.skeleton.value && !records" class="p-3" />
    <BusyRegion v-else class="flex flex-col" v-bind="loading.region.value">
      <div class="flex flex-col">
        <div class="flex min-w-0 flex-col border-b border-border">
          <RecordsBySource
            v-if="records"
            :data="records"
            :has-newer="pager.hasNewer.value"
            :busy="loading.busy.value"
            @newer="pager.newer"
            @older="older"
          />
        </div>
        <div class="flex min-w-0 flex-col">
          <template v-if="versions">
            <Panel>
              <template #header>
                <PanelHeader title="Per record" />
              </template>
              <RecordVersionsTable
                v-if="versions.items.length > 0 || versionsPager.hasNewer.value"
                :page="versions"
              />
              <PanelEmpty v-else data-testid="record-versions-empty">
                No records in the window.
              </PanelEmpty>
            </Panel>
            <PaginationBar
              v-if="
                versions.nextCursor !== null || versionsPager.hasNewer.value
              "
              docked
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
  </EnvironmentViewPage>
</template>
