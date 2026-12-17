<script setup lang="ts">
/**
 * The calls of one App calls group, newest first: the real path, not the template.
 * Fetched when the group opens, a page at a time. A compact table: call, status, duration, when, access, span.
 */

import { keepPreviousData, useQuery } from "@tanstack/vue-query";
import { computed, watch } from "vue";
import { useAfterDelay } from "@/composables/useAfterDelay";
import { useKeysetPager } from "@/composables/useKeysetPager";
import type { AppCallGroup } from "#shared/data-views";
import { Button } from "@/components/ui/button";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import { orpc } from "@/lib/orpc";
import { Badge } from "@/components/ui/badge";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { formatDateTime, formatMs } from "@/lib/format";
import { spanTo } from "@/lib/trace-links";
import { accessMark, operationText } from "@/lib/turn-view";
import { RouterLink } from "vue-router";
import PaginationBar from "@/components/views/PaginationBar.vue";

const props = defineProps<{
  group: AppCallGroup;
  /** `from` and `to` of the window the groups were counted in. */
  window: { from: string; to: string };
  environmentId: string;
}>();

const pathOf = useEnvPathOf();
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
      <div class="overflow-x-auto">
        <table class="w-full min-w-[40rem] text-left text-xs">
          <caption class="sr-only">
            Calls of the group, newest first
          </caption>
          <thead>
            <tr
              class="sticky top-0 z-[1] bg-sidebar text-[11px] tracking-[0.08em] text-muted-foreground uppercase"
            >
              <th scope="col" class="h-7 px-3.5 font-medium">Call</th>
              <th scope="col" class="h-7 px-2 font-medium">Status</th>
              <th scope="col" class="h-7 px-2 text-right font-medium">
                Duration
              </th>
              <th scope="col" class="h-7 px-2 font-medium">When</th>
              <th scope="col" class="h-7 px-2 font-medium">Access</th>
              <th scope="col" class="h-7 px-3.5 font-medium">Span</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-border/60">
            <tr
              v-for="c in data.items"
              :key="c.id"
              class="align-top"
              data-testid="operation"
              :data-protocol="c.protocol"
              :data-access="c.access"
              :data-method="c.method ?? ''"
              :data-status="c.status ?? 'unknown'"
            >
              <td class="min-w-0 px-3.5 py-1 text-sm">
                <span
                  class="[overflow-wrap:anywhere]"
                  data-testid="operation-text"
                  >{{
                    operationText({ ...c, statusCode: null, durationMs: null })
                  }}</span
                >
                <span
                  v-if="c.declaredOperation !== null"
                  class="ml-2 text-xs text-muted-foreground"
                  data-testid="operation-declared"
                  >declared {{ c.declaredOperation }}</span
                >
                <span
                  v-if="c.protocol === 'mcp' && c.sides.join() === 'server'"
                  class="ml-2 text-xs text-muted-foreground"
                  data-testid="operation-unpaired"
                  >server side, unpaired</span
                >
                <details
                  v-if="c.transport.length > 0"
                  class="text-xs text-muted-foreground"
                  data-testid="operation-transport"
                >
                  <summary class="cursor-pointer">
                    transport · {{ c.transport.length }}
                    {{ c.transport.length === 1 ? "call" : "calls" }}
                  </summary>
                  <ul class="mt-1 pl-4">
                    <li v-for="t in c.transport" :key="t.id">
                      {{ operationText(t) }}
                    </li>
                  </ul>
                </details>
              </td>
              <td class="px-2 py-1 whitespace-nowrap tabular-nums">
                <span
                  v-if="c.status === 'error'"
                  class="font-medium text-destructive"
                  data-testid="operation-failed"
                  >Failed<template v-if="c.statusCode !== null">
                    {{ c.statusCode }}</template
                  ></span
                >
                <span v-else-if="c.statusCode !== null">{{
                  c.statusCode
                }}</span>
              </td>
              <td class="px-2 py-1 text-right whitespace-nowrap tabular-nums">
                {{ c.durationMs === null ? "" : formatMs(c.durationMs) }}
              </td>
              <td
                class="px-2 py-1 whitespace-nowrap text-muted-foreground"
                data-testid="operation-time"
              >
                {{ formatDateTime(c.startedAt) }}
              </td>
              <td class="px-2 py-1 whitespace-nowrap">
                <Badge
                  v-if="c.access === 'write'"
                  variant="outline"
                  data-testid="operation-access"
                  data-access="write"
                  >{{ accessMark(c) }}</Badge
                >
                <span
                  v-else
                  class="text-muted-foreground"
                  data-testid="operation-access"
                  :data-access="c.access"
                  >{{ accessMark(c) }}</span
                >
              </td>
              <td class="px-3.5 py-1">
                <RouterLink
                  :to="spanTo(pathOf, c.span)"
                  class="text-primary underline-offset-2 hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50 outline-none rounded-sm"
                  data-testid="operation-span-link"
                  >span</RouterLink
                >
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <PaginationBar
        v-if="data.nextCursor !== null || pager.hasNewer.value"
        :shown="data.items.length"
        :has-newer="pager.hasNewer.value"
        :has-older="data.nextCursor !== null"
        :busy="isFetching"
        noun="calls"
        docked
        @newer="pager.newer"
        @older="older"
      />
    </template>
  </div>
</template>
