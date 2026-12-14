<script setup lang="ts">
import { RouterLink } from "vue-router";
import SortableHeader from "@/components/views/SortableHeader.vue";
import { TRACE_SORT_OPTIONS } from "#shared/trace-read";
import { Copy } from "@lucide/vue";
import { useClipboard } from "@vueuse/core";
import type { TraceSummary } from "#shared/trace-read";
import { Badge } from "@/components/ui/badge";
import { formatDateTime } from "@/lib/format";
import { rememberTraceList } from "./list-state";
const props = defineProps<{
  sort: string;
  /** The window is longer than the sorts that no index serves accept. */
  longWindow: boolean;
  rows: TraceSummary[];
  base: string;
  query: Record<string, string>;
}>();
const { copy } = useClipboard();
/** A span name other than the title, shown under it. */
const otherName = (row: TraceSummary) =>
  row.spanNames.find((n) => n !== row.name);
defineEmits<{ sort: [value: string] }>();
/** `aria-sort` of the column header of `field`: the direction when the list is sorted by it. */
const ariaSort = (field: string): "ascending" | "descending" | "none" => {
  const active = TRACE_SORT_OPTIONS.find(
    (o) => o.field === field && o.value === props.sort,
  );
  if (active === undefined) return "none";
  return active.direction === "asc" ? "ascending" : "descending";
};
</script>
<template>
  <div
    class="overflow-hidden rounded-lg border bg-card"
    role="table"
    aria-label="Traces"
    data-testid="trace-list"
  >
    <div
      role="row"
      class="hidden grid-cols-[minmax(0,2fr)_minmax(0,1.3fr)_9rem_7rem_4rem_4rem] gap-3 border-b px-4 py-2 text-xs text-muted-foreground lg:grid"
    >
      <div role="columnheader" class="min-w-0" :aria-sort="ariaSort('name')">
        <SortableHeader
          type="trace"
          field="name"
          :current="sort"
          :options="TRACE_SORT_OPTIONS"
          :long-window="longWindow"
          @sort="$emit('sort', $event)"
        />
      </div>
      <div role="columnheader" class="min-w-0" :aria-sort="ariaSort('service')">
        <SortableHeader
          type="trace"
          field="service"
          :current="sort"
          :options="TRACE_SORT_OPTIONS"
          :long-window="longWindow"
          @sort="$emit('sort', $event)"
        />
      </div>
      <div
        role="columnheader"
        class="min-w-0"
        :aria-sort="ariaSort('received')"
      >
        <SortableHeader
          type="trace"
          field="received"
          :current="sort"
          :options="TRACE_SORT_OPTIONS"
          :long-window="longWindow"
          @sort="$emit('sort', $event)"
        />
      </div>
      <div
        role="columnheader"
        class="min-w-0"
        :aria-sort="ariaSort('duration')"
      >
        <SortableHeader
          type="trace"
          field="duration"
          :current="sort"
          :options="TRACE_SORT_OPTIONS"
          :long-window="longWindow"
          @sort="$emit('sort', $event)"
        />
      </div>
      <div role="columnheader" class="min-w-0" :aria-sort="ariaSort('spans')">
        <SortableHeader
          type="trace"
          field="spans"
          :current="sort"
          :options="TRACE_SORT_OPTIONS"
          :long-window="longWindow"
          @sort="$emit('sort', $event)"
        />
      </div>
      <div role="columnheader" class="min-w-0" :aria-sort="ariaSort('errors')">
        <SortableHeader
          type="trace"
          field="errors"
          :current="sort"
          :options="TRACE_SORT_OPTIONS"
          :long-window="longWindow"
          @sort="$emit('sort', $event)"
        />
      </div>
    </div>
    <div role="rowgroup" class="divide-y">
      <div
        v-for="r in rows"
        :key="r.traceRef"
        role="row"
        class="grid min-w-0 gap-2 border-l-2 border-l-primary/30 px-4 py-3 text-sm transition-colors hover:bg-accent/30 lg:grid-cols-[minmax(0,2fr)_minmax(0,1.3fr)_9rem_7rem_4rem_4rem] lg:items-center lg:gap-3"
        data-testid="trace-row"
        :data-trace-ref="r.traceRef"
        :data-received-at="r.lastReceivedAt"
      >
        <div role="cell" class="min-w-0">
          <RouterLink
            :to="{ path: `${base}/${r.traceRef}` }"
            class="block truncate font-medium hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
            :title="r.name"
            data-testid="trace-link"
            @click="rememberTraceList(props.base, props.query)"
            >{{ r.name }}</RouterLink
          >
          <div class="mt-1 flex flex-wrap items-center gap-2">
            <Badge variant="soft">Observed</Badge
            ><Badge v-if="r.errorCount" variant="destructive">Error</Badge
            ><button
              type="button"
              class="rounded text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
              :aria-label="`Copy trace ID ${r.traceId}`"
              :title="r.traceId"
              data-testid="copy-trace-id"
              @click="copy(r.traceId)"
            >
              <Copy class="size-4" />
            </button>
          </div>
          <p
            v-if="otherName(r)"
            class="truncate text-xs text-muted-foreground"
            :title="otherName(r)"
          >
            {{ otherName(r) }}
          </p>
        </div>
        <span
          role="cell"
          class="min-w-0 truncate"
          :title="r.serviceNames.slice(0, 2).join(', ')"
          >{{ r.serviceNames.slice(0, 2).join(", ") || "—" }}</span><span
          role="cell"
          class="text-muted-foreground"
          >{{ formatDateTime(r.lastReceivedAt) }}</span
        ><span role="cell">{{
          r.durationMs === null ? "—" : `${r.durationMs.toFixed(2)} ms`
        }}</span
        ><span role="cell"
          >{{ r.spanCount }} <span class="lg:hidden">spans</span></span
        ><span role="cell"
          >{{ r.errorCount }} <span class="lg:hidden">errors</span></span
        >
      </div>
    </div>
  </div>
</template>
