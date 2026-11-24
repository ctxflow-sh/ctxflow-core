<script setup lang="ts">
/**
 * "Never retrieved" tab of Catalog: loads `GET /api/environments/:environmentId/data/never-retrieved`
 * for the range and level, pages it with the keyset cursor and renders it. Loading and error
 * states here; an unavailable figure is the API's answer and renders as "n/a" with its reason.
 */
import type { NeverRetrieved, NeverRetrievedLevel } from "#shared/data-views";
import NeverRetrievedView from "@/components/views/NeverRetrieved.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Skeleton } from "@/components/ui/skeleton";

const props = defineProps<{
  environmentId: string;
  /** The `?from=&to=` range, ISO 8601. */
  range: { from?: string; to?: string };
  rangeKey: string;
}>();

const level = ref<NeverRetrievedLevel>("documents");
const pager = useKeysetPager();
const { data, error, refresh } = useFetch<NeverRetrieved>(
  () =>
    `/api/environments/${encodeURIComponent(props.environmentId)}/data/never-retrieved`,
  {
    query: computed(() => ({
      ...props.range,
      level: level.value,
      cursor: pager.cursor.value,
    })),
  },
);

/** A new range or level starts from the first page. */
watch([() => props.rangeKey, level], () => pager.reset());
function older(): void {
  const next = data.value?.result.value?.page.nextCursor;
  if (next) pager.older(next);
}
defineExpose({ refresh });
</script>

<template>
  <NeverRetrievedView
    v-if="data"
    v-model:level="level"
    :data="data"
    :has-newer="pager.hasNewer.value"
    @newer="pager.newer()"
    @older="older"
  >
    <template #tabs><slot name="tabs" /></template>
  </NeverRetrievedView>
  <div v-else class="flex flex-col gap-4">
    <slot name="tabs" />
    <ViewError
      v-if="error"
      what="the never retrieved chunks"
      @retry="refresh()"
    />
    <div v-else class="flex flex-col gap-3" data-testid="never-loading">
      <Skeleton class="h-24 w-full" />
      <Skeleton class="h-40 w-full" />
    </div>
  </div>
</template>
