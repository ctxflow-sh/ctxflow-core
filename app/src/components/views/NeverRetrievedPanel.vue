<script setup lang="ts">
/**
 * "Never retrieved" tab of Catalog: loads `GET /api/v1/environments/:environmentId/data/never-retrieved`
 * for the range and level, pages it with the keyset cursor and renders it. Loading and error
 * states here; an unavailable figure is the API's answer and renders as "n/a" with its reason.
 */

import { computed, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useKeysetPager } from "@/composables/useKeysetPager";
import { useWindowRead, type ViewReads } from "@/composables/useWindowRead";
import BusyRegion from "@/components/views/BusyRegion.vue";
import NeverRetrievedView from "@/components/views/NeverRetrieved.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Skeleton } from "@/components/ui/skeleton";
import { getNeverRetrievedOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type { AnalyticsNeverRetrievedPageBody } from "@/generated/api/types.gen";

type NeverRetrievedLevel = AnalyticsNeverRetrievedPageBody["level"];

const props = defineProps<{
  environmentId: string;
  /** The range, ISO 8601. */
  range: { from: string; to: string };
  rangeKey: string;
  /** The reads of the page this panel belongs to (its loading state). */
  reads: ViewReads;
  /** The page is busy (reads running) and dims the data it already shows. */
  busy: boolean;
  dimmed: boolean;
  /** A range is being put back: the pager keeps its position. */
  restoring: boolean;
}>();

const route = useRoute();
const router = useRouter();
/** The level is in the URL (`level=chunks`); without it, documents. */
const level = computed<NeverRetrievedLevel>({
  get: () => (route.query.level === "chunks" ? "chunks" : "documents"),
  set: (next) =>
    void router.replace({
      query: {
        ...route.query,
        level: next === "documents" ? undefined : next,
      },
    }),
});
const pager = useKeysetPager();
const { data, error, refresh } = useWindowRead(props.reads, {
  query: () =>
    getNeverRetrievedOptions({
      path: { environmentId: props.environmentId },
      query: { level: level.value, cursor: pager.cursor.value, ...props.range },
    }),
});
// The level comes back with the URL.
props.reads.restorePoint(pager.snapshot, pager.restore);

/** A new range or level starts from the first page. */
watch([() => props.rangeKey, level], () => {
  if (!props.restoring) pager.reset();
});
function older(): void {
  const next = data.value?.result.value?.page.nextCursor;
  if (next) pager.older(next);
}
defineExpose({ refresh });
</script>

<template>
  <div class="contents">
    <BusyRegion
      v-if="data"
      class="flex min-h-0 flex-1 flex-col"
      :busy="busy"
      :dimmed="dimmed"
    >
      <NeverRetrievedView
        v-model:level="level"
        :data="data"
        :has-newer="pager.hasNewer.value"
        :busy="busy"
        @newer="pager.newer()"
        @older="older"
      >
        <template #tabs><slot name="tabs" /></template>
      </NeverRetrievedView>
    </BusyRegion>
    <template v-else>
      <Toolbar>
        <template #leading><slot name="tabs" /></template>
      </Toolbar>
      <ViewError
        v-if="error"
        class="m-3"
        what="the never retrieved chunks"
        @retry="refresh()"
      />
      <div v-else class="flex flex-col gap-3 p-3" data-testid="never-loading">
        <Skeleton class="h-24 w-full" />
        <Skeleton class="h-40 w-full" />
      </div>
    </template>
  </div>
</template>
