<script setup lang="ts">
/**
 * One record: its latest version, when it was last written and read, every write of it (version
 * history, newest first, with the turn, the steps around the write and the call that caused it) and
 * the turns that read it. The record is named by `source` and `id` in the query: either may hold a `/`.
 */

import { computed, ref, watch } from "vue";
import { useRoute, RouterLink } from "vue-router";
import { useKeysetPager } from "@/composables/useKeysetPager";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { ORPCError } from "@orpc/client";
import { keepPreviousData, useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { ChevronLeft } from "@lucide/vue";
import type { RecordSummary } from "#shared/record-detail";
import { turnLabel } from "#shared/display-name";
import QueryState from "@/components/app/QueryState.vue";
import CopyId from "@/components/app/CopyId.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import ProvenanceSheet from "@/components/views/ProvenanceSheet.vue";
import { Badge } from "@/components/ui/badge";
import RecordWriteCard from "@/components/views/RecordWriteCard.vue";
import StatTile from "@/components/views/StatTile.vue";
import ViewError from "@/components/views/ViewError.vue";
import type { ProvenanceStart } from "@/composables/useProvenanceGraph";
import { isAbort, isNotFound } from "@/lib/errors";
import { orpc } from "@/lib/orpc";
import { formatDateTime } from "@/lib/format";
import { writtenVersion } from "@/lib/turn-view";

const view = useEnvironmentView();
const route = useRoute();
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

/** The write whose lineage is open (an index in the page); null: the sheet is closed. */
const lineageOf = ref<number | null>(null);
const lineageStart = computed<ProvenanceStart | null>(() => {
  const w =
    lineageOf.value === null
      ? undefined
      : record.value?.versions.items[lineageOf.value];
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
    <div class="mx-auto max-w-5xl pb-16">
      <RouterLink
        :to="view.pathOf('records')"
        class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
        data-testid="back-to-records"
      >
        <ChevronLeft class="size-4" /> Records
      </RouterLink>
      <EnvironmentGate
        :state="view.state.value"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="view.recheck"
      >
        <ViewError v-if="failed" what="the record" @retry="refresh()" />
        <div
          v-else-if="record && summary"
          class="flex flex-col gap-6"
          data-testid="record-detail"
        >
          <header class="flex flex-col gap-1">
            <h1
              class="font-mono text-2xl font-semibold tracking-[-0.02em] break-all"
              data-testid="view-title"
            >
              {{ name }}
            </h1>
            <p
              class="flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground"
            >
              <span v-if="record.source !== ''"
                >source {{ record.source }}</span
              >
              <span class="inline-flex items-center gap-1"
                >· id
                <CopyId :value="record.id" label="record id" testid="record-id"
              /></span>
            </p>
          </header>

          <section
            class="grid grid-cols-2 gap-3 md:grid-cols-4"
            data-testid="record-facts"
          >
            <StatTile
              label="Latest version"
              :value="
                summary.writeCount === 0
                  ? 'never written'
                  : (writtenVersion(summary.latestVersion) ?? 'no version')
              "
            />
            <StatTile label="Last written" :value="at(summary.lastWrittenAt)" />
            <StatTile label="Last read" :value="at(summary.lastReadAt)" />
            <StatTile label="Writes" :value="summary.writeCount" />
          </section>

          <section class="flex flex-col gap-2" data-testid="record-history">
            <h2 class="text-sm font-medium">Version history</h2>
            <template
              v-if="record.versions.items.length > 0 || pager.hasNewer.value"
            >
              <ul class="flex flex-col gap-3">
                <RecordWriteCard
                  v-for="(w, i) in record.versions.items"
                  :key="`${w.writtenAt}-${i}`"
                  :write="w"
                  @lineage="lineageOf = i"
                />
              </ul>
              <PaginationBar
                v-if="
                  record.versions.nextCursor !== null || pager.hasNewer.value
                "
                :shown="record.versions.items.length"
                :has-newer="pager.hasNewer.value"
                :has-older="record.versions.nextCursor !== null"
                noun="writes"
                order="newest first"
                @newer="pager.newer"
                @older="olderWrites"
              />
            </template>
            <p
              v-else
              class="rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
              data-testid="record-no-writes"
            >
              No write of this record was reported.
            </p>
          </section>

          <section
            v-if="summary.reads.total > 0"
            class="flex flex-col gap-2"
            data-testid="record-reads"
          >
            <h2 class="text-sm font-medium">
              Reads
              <span class="font-normal text-muted-foreground"
                >· {{ summary.reads.total }}, latest first</span
              >
            </h2>
            <ul
              class="divide-y divide-border rounded-lg border border-border bg-card"
            >
              <li
                v-for="(r, i) in summary.reads.items"
                :key="`${r.turnRef}-${i}`"
                class="flex flex-wrap items-baseline gap-x-3 px-4 py-2 text-sm"
                data-testid="record-read"
              >
                <RouterLink
                  :to="view.pathOf(`turns/${r.turnRef}`)"
                  class="text-primary underline-offset-2 hover:underline"
                  >{{ turnLabel(r.turnSeq) }}</RouterLink
                >
                <span>{{ r.tool }}</span>
                <Badge
                  v-if="r.version !== null"
                  variant="secondary"
                  data-testid="record-read-version"
                  >{{ writtenVersion(r.version) }}</Badge
                >
                <span class="text-xs text-muted-foreground">{{
                  formatDateTime(r.readAt)
                }}</span>
              </li>
            </ul>
          </section>

          <ProvenanceSheet
            v-if="lineageStart"
            :open="true"
            :environment-id="view.environmentId"
            :start="lineageStart"
            :name="name"
            :turn-to="(ref) => view.pathOf(`turns/${ref}`)"
            :run-to="(ref) => view.pathOf(`pipelines/${ref}`)"
            @update:open="
              (o) => {
                if (!o) lineageOf = null;
              }
            "
          />
        </div>
      </EnvironmentGate>
    </div>
  </QueryState>
</template>
