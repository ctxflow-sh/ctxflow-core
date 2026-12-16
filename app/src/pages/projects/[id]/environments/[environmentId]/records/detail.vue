<script setup lang="ts">
/**
 * One record: its latest version, when it was last written and read, every write of it (version
 * history, newest first, one selectable row each) and the turns that read it. The selected write
 * (`version` in the query) opens in a panel with its lineage and its detail (the turn, the steps
 * around the write and the call that caused it); from `lg` the newest write is open by default. The record is named by `source` and `id` in the query: either may hold a `/`.
 */

import { computed, ref, watch } from "vue";
import { useRoute, useRouter, RouterLink } from "vue-router";
import { useKeysetPager } from "@/composables/useKeysetPager";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { ORPCError } from "@orpc/client";
import { keepPreviousData, useQuery } from "@tanstack/vue-query";
import { useMediaQuery, useTitle } from "@vueuse/core";
import { ChevronLeft } from "@lucide/vue";
import type { RecordSummary } from "#shared/record-detail";
import QueryState from "@/components/app/QueryState.vue";
import CopyId from "@/components/app/CopyId.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import ProvenanceChain from "@/components/views/ProvenanceChain.vue";
import RecordHistoryTable from "@/components/views/RecordHistoryTable.vue";
import RecordReads from "@/components/views/RecordReads.vue";
import RecordWriteCard from "@/components/views/RecordWriteCard.vue";
import SplitView from "@/components/views/SplitView.vue";
import ViewError from "@/components/views/ViewError.vue";
import type { ProvenanceStart } from "@/composables/useProvenanceGraph";
import { isAbort, isNotFound } from "@/lib/errors";
import { orpc } from "@/lib/orpc";
import { formatDateTime } from "@/lib/format";
import { findWrite, writeKeys } from "@/lib/record-history";
import { writtenVersion } from "@/lib/turn-view";
import ViewHeader from "@/components/views/ViewHeader.vue";

const view = useEnvironmentView();
const route = useRoute();
const router = useRouter();
const source = String(route.query.source ?? "");
const id = String(route.query.id ?? "");
/** A record without an id, or one that does not exist, is a 404 of the whole page. */
const missingId = id === "";
const pager = useKeysetPager();
const {
  data: record,
  error,
  isPending,
  refetch: refresh,
} = useQuery(
  computed(() => ({
    ...orpc.envReads.data.record.queryOptions({
      input: {
        environmentId: view.environmentId,
        source,
        id,
        cursor: pager.cursor.value,
      },
    }),
    // The page on screen stays until the next one arrives.
    placeholderData: keepPreviousData,
    enabled: view.ready.value && !missingId,
  })),
);
const failure = computed<unknown>(() => {
  if (view.error.value) return view.error.value;
  return missingId || isNotFound(error.value)
    ? new ORPCError("NOT_FOUND", { status: 404, message: "Record not found" })
    : null;
});
/** The facts and reads come with the first page only: the page keeps them while it moves on. */
const summary = ref<RecordSummary | null>(null);
watch(
  record,
  (r) => {
    if (r?.summary) summary.value = r.summary;
  },
  { immediate: true },
);
const failed = computed(
  () =>
    error.value !== undefined && error.value !== null && !isAbort(error.value),
);
const name = computed(() => (source === "" ? id : `${source} · ${id}`));
useTitle(() => `${name.value} · Records · ctxflow`);

/** `version` of the query: the selected write (see `writeKey`); null when none is. */
const selectedKey = computed(() => {
  const v = route.query.version;
  return typeof v === "string" && v !== "" ? v : null;
});
/** A user closed the panel while it was open by default (from `lg`). */
const dismissed = ref(false);
const wide = useMediaQuery("(min-width: 1024px)");
const writes = computed(() => record.value?.versions.items ?? []);
/** The key of each write of the page (see `writeKeys`). */
const keys = computed(() => writeKeys(writes.value));
/** The write named by `version`; none when the key is not on the loaded page. */
const selected = computed(() => findWrite(writes.value, selectedKey.value));
/** The write of the panel: the selected one; from `lg` the newest one by default. */
const current = computed(
  () =>
    selected.value ??
    (wide.value && !dismissed.value ? writes.value[0] : undefined),
);
const panelOpen = computed(() => current.value !== undefined);
const currentKey = computed(() =>
  current.value
    ? (keys.value[writes.value.indexOf(current.value)] ?? null)
    : null,
);
function select(key: string | null): void {
  dismissed.value = key === null;
  const query = { ...route.query };
  if (key === null) delete query.version;
  else query.version = key;
  void router.replace({ query });
}
// A key that is not on the loaded page is no selection: it leaves the URL.
watch(record, (r) => {
  if (r && selectedKey.value !== null && selected.value === undefined) {
    select(null);
    dismissed.value = false;
  }
});
const lineageStart = computed<ProvenanceStart | null>(() => {
  const w = current.value;
  if (w === undefined || record.value === null || record.value === undefined)
    return null;
  return {
    start: "artifact",
    kind: "record",
    ref: record.value.sourceId,
    ...(w.version === null ? {} : { version: `v:${w.version}` }),
  };
});
function olderWrites(): void {
  const next = record.value?.versions.nextCursor;
  if (next) pager.older(next);
}
const at = (iso: string | null): string =>
  iso === null ? "never" : formatDateTime(iso);
</script>

<template>
  <QueryState
    :pending="
      view.pending.value || (view.ready.value && !missingId && isPending)
    "
    :error="failure"
    @retry="view.reload()"
  >
    <EdgePage>
      <EnvironmentGate
        edge
        :state="view.state.value"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="view.recheck"
      >
        <ViewError
          v-if="failed"
          class="m-4"
          what="the record"
          @retry="refresh()"
        />
        <div
          v-else-if="record && summary"
          class="flex min-h-0 flex-1 flex-col"
          data-testid="record-detail"
        >
          <ViewHeader :title="name" />
          <div
            class="flex h-10 shrink-0 items-center gap-3 border-b border-border px-3.5 text-sm"
          >
            <RouterLink
              :to="view.pathOf('records')"
              class="inline-flex items-center gap-1 text-muted-foreground hover:text-foreground"
              data-testid="back-to-records"
            >
              <ChevronLeft class="size-4" aria-hidden="true" /> Records
            </RouterLink>
            <span
              v-if="record.source !== ''"
              class="truncate text-muted-foreground"
              >source {{ record.source }}</span
            >
            <span
              class="inline-flex min-w-0 items-center gap-1 text-muted-foreground"
              >id
              <CopyId :value="record.id" label="record id" testid="record-id"
            /></span>
          </div>

          <div :class="panelOpen && 'max-md:hidden'" data-testid="record-facts">
            <KpiStrip>
              <KpiTile
                title="Latest version"
                :value="
                  summary.writeCount === 0
                    ? 'never written'
                    : (writtenVersion(summary.latestVersion) ?? 'no version')
                "
              />
              <KpiTile
                title="Last written"
                :value="at(summary.lastWrittenAt)"
              />
              <KpiTile title="Last read" :value="at(summary.lastReadAt)" />
              <KpiTile title="Writes" :value="summary.writeCount" />
            </KpiStrip>
          </div>

          <SplitView
            :open="panelOpen"
            storage-key="record-detail"
            label="Record versions"
            @close="select(null)"
          >
            <template #list>
              <div class="flex h-full min-h-0 flex-col">
                <Panel scroll data-testid="record-history">
                  <template #header>
                    <PanelHeader
                      title="Version history"
                      :count="summary.writeCount"
                    />
                  </template>
                  <RecordHistoryTable
                    v-if="writes.length > 0"
                    :writes="writes"
                    :keys="keys"
                    :selected="currentKey"
                    @select="select"
                  />
                  <p
                    v-else
                    class="m-3 rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
                    data-testid="record-no-writes"
                  >
                    No write of this record was reported.
                  </p>
                  <RecordReads
                    v-if="!panelOpen && summary.reads.total > 0"
                    :total="summary.reads.total"
                    :items="summary.reads.items"
                  />
                </Panel>
                <PaginationBar
                  v-if="
                    record.versions.nextCursor !== null || pager.hasNewer.value
                  "
                  docked
                  :shown="writes.length"
                  :has-newer="pager.hasNewer.value"
                  :has-older="record.versions.nextCursor !== null"
                  noun="writes"
                  order="newest first"
                  @newer="pager.newer"
                  @older="olderWrites"
                />
              </div>
            </template>
            <template #detail-header>
              <span
                class="truncate text-[11px] tracking-[0.08em] text-muted-foreground uppercase"
                data-testid="record-panel-title"
                >Lineage ·
                {{
                  current
                    ? (writtenVersion(current.version) ?? "no version")
                    : ""
                }}</span
              >
            </template>
            <template #detail>
              <div v-if="current" data-testid="record-panel">
                <ProvenanceChain
                  v-if="lineageStart"
                  class="p-3.5"
                  :environment-id="view.environmentId"
                  :start="lineageStart"
                  :name="name"
                  :turn-to="(ref) => view.pathOf(`turns/${ref}`)"
                  :run-to="(ref) => view.pathOf(`pipelines/${ref}`)"
                />
                <RecordWriteCard
                  :write="current"
                  class="border-t border-border"
                />
                <RecordReads
                  v-if="summary.reads.total > 0"
                  class="border-t border-border"
                  :total="summary.reads.total"
                  :items="summary.reads.items"
                />
              </div>
            </template>
          </SplitView>
        </div>
      </EnvironmentGate>
    </EdgePage>
  </QueryState>
</template>
