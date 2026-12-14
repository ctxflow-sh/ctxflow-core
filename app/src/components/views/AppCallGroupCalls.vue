<script setup lang="ts">
/**
 * The calls of one App calls group, newest first: the real path, not the template.
 * Fetched when the group opens, a page at a time.
 */

import { keepPreviousData, useQuery } from "@tanstack/vue-query";
import { computed, watch } from "vue";
import { useAfterDelay } from "@/composables/useAfterDelay";
import { useKeysetPager } from "@/composables/useKeysetPager";
import type { AppCallGroup } from "#shared/data-views";
import { Button } from "@/components/ui/button";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import { orpc } from "@/lib/orpc";
import OperationLine from "@/components/views/OperationLine.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";

const props = defineProps<{
  group: AppCallGroup;
  /** `from` and `to` of the window the groups were counted in. */
  window: { from: string; to: string };
  environmentId: string;
}>();

const pager = useKeysetPager();
const { data, error, isFetching, refetch } = useQuery(
  computed(() =>
    orpc.envReads.data.appCallRows.queryOptions({
      // The page on screen stays until the next one arrives.
      placeholderData: keepPreviousData,
      input: {
        environmentId: props.environmentId,
        ...props.window,
        protocol: props.group.protocol,
        serviceName: props.group.serviceName ?? undefined,
        host: props.group.host ?? undefined,
        targetTemplate: props.group.targetTemplate ?? undefined,
        transport: props.group.transport ?? undefined,
        cursor: pager.cursor.value,
      },
    }),
  ),
);
/** The skeleton and the pagination spinner wait like every loading part. */
const loadingLate = useAfterDelay(isFetching);
watch(
  () => props.window,
  () => pager.reset(),
);
function older(): void {
  const next = data.value?.nextCursor;
  if (next) pager.older(next);
}
</script>

<template>
  <div data-testid="app-call-group-calls">
    <div
      v-if="error"
      class="flex items-center gap-3 text-sm"
      data-testid="app-call-group-error"
    >
      <span class="text-destructive">The calls could not be loaded.</span>
      <Button
        variant="outline"
        size="sm"
        data-testid="app-call-group-retry"
        @click="refetch()"
      >
        Try again
      </Button>
    </div>
    <ListSkeleton v-else-if="loadingLate && !data" :rows="3" />
    <template v-else-if="data">
      <ul class="divide-y divide-border/60">
        <OperationLine v-for="c in data.items" :key="c.id" :op="c" show-time />
      </ul>
      <PaginationBar
        v-if="data.nextCursor !== null || pager.hasNewer.value"
        :shown="data.items.length"
        :has-newer="pager.hasNewer.value"
        :has-older="data.nextCursor !== null"
        :busy="isFetching"
        noun="calls"
        @newer="pager.newer"
        @older="older"
      />
    </template>
  </div>
</template>
