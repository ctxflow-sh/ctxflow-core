<script setup lang="ts">
/** Records read by the tools of an environment, by data source. */
import type { RecordsRead, RecordVersionsPage } from "#shared/data-views";
import RecordVersionsTable from "@/components/views/RecordVersionsTable.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import RecordsBySource from "@/components/views/RecordsBySource.vue";
import WindowNote from "@/components/views/WindowNote.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import { Badge } from "@/components/ui/badge";
import { rangeText } from "@/lib/range";

const env = await useEnvironmentView();
useHead({ title: () => `Records · ${env.environmentName} · ctxflow` });

const {
  data: records,
  error,
  refresh,
  pager,
  older,
} = await usePagedDataView<RecordsRead>(env, "records");

// The records one by one need a window: the range, at most the last 30 days.
const versionsPager = useKeysetPager();
const {
  data: versions,
  error: versionsError,
  refresh: refreshVersions,
} = await useFetch<RecordVersionsPage>(
  `/api/environments/${encodeURIComponent(env.environmentId)}/data/record-versions`,
  {
    query: computed(() => ({
      ...env.callWindow.value,
      cursor: versionsPager.cursor.value,
    })),
  },
);
watch(env.rangeKey, () => versionsPager.reset());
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
  <div class="mx-auto max-w-6xl">
    <RangePicker
      :preset="env.rangePreset.value"
      :range="env.range.value"
      @select="env.setRange"
      @apply="env.setCustomRange"
    />
    <ViewHeader title="Records" />
    <WindowNote :note="env.callWindowNote.value" />
    <EnvironmentGate
      :state="env.state.value"
      :caps="env.caps.value"
      :keys-href="env.keysHref"
      :keys="env.keys.value"
      @check="env.recheck"
    >
      <ViewError
        v-if="error || versionsError"
        what="the records"
        @retry="retry"
      />
      <RecordsBySource
        v-else-if="records"
        :data="records"
        :has-newer="pager.hasNewer.value"
        @newer="pager.newer"
        @older="older"
      />
      <template v-if="!error && !versionsError && versions">
        <div class="mt-6 mb-2 flex flex-wrap items-center gap-2">
          <h2 class="text-sm font-medium">Per record</h2>
          <Badge
            variant="outline"
            class="text-muted-foreground"
            data-testid="record-versions-window"
            >{{ rangeText(versions.window.from, versions.window.to) }}</Badge
          >
        </div>
        <RecordVersionsTable
          v-if="versions.items.length > 0 || versionsPager.hasNewer.value"
          :page="versions"
          :has-newer="versionsPager.hasNewer.value"
          @newer="versionsPager.newer"
          @older="olderVersions"
        />
        <p
          v-else
          class="rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
          data-testid="record-versions-empty"
        >
          No records in the window.
        </p>
      </template>
    </EnvironmentGate>
  </div>
</template>
