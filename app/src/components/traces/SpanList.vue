<script setup lang="ts">
/**
 * Received spans as dense rows: the name is the row link (it opens the span's trace in the split of
 * the explorer with the span selected); service, received time, duration and status follow. A table
 * from `lg`, a card per span below.
 */
import { RouterLink, type RouteLocationRaw } from "vue-router";
import TimingCell from "@/components/traces/TimingCell.vue";
import {
  formatDateTime,
  formatMs,
  MS_ELAPSED,
  spanStatusText,
} from "@/lib/format";
import SortedHead from "@/components/traces/SortedHead.vue";
import CopyId from "@/components/app/CopyId.vue";
import { SPAN_SORT_OPTIONS } from "#shared/trace-read";
import { Badge } from "@/components/ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableRow,
} from "@/components/ui/table";
import { CARDS_LG } from "@/lib/table-cards";
import type { TraceSpanSummary as SpanSummary } from "@/generated/api/types.gen";

defineProps<{
  sort: string;
  /** The window is longer than the sorts that no index serves accept. */
  longWindow: boolean;
  rows: SpanSummary[];
  /** Where a row leads: the explorer with the trace of this span open and the span selected. */
  rowTo: (row: SpanSummary) => RouteLocationRaw;
  /** Ref of the span selected in the split. */
  selected?: string;
}>();
defineEmits<{ sort: [value: string] }>();
const COLUMNS = [
  { field: "name", class: "w-[40%]" },
  { field: "service", class: "w-[16%]" },
  { field: "received", class: "" },
  { field: "duration", class: "" },
  { field: "status", class: "" },
] as const;
</script>
<template>
  <Table
    size="dense"
    :class="CARDS_LG.table"
    aria-label="Spans"
    data-testid="span-list"
  >
    <SortedHead
      type="span"
      :columns="COLUMNS"
      :options="SPAN_SORT_OPTIONS"
      :sort="sort"
      :long-window="longWindow"
      @sort="$emit('sort', $event)"
    >
      <TableHead>Trace</TableHead>
    </SortedHead>
    <TableBody :class="CARDS_LG.body">
      <TableRow
        v-for="r in rows"
        :key="r.spanRef"
        :class="CARDS_LG.row"
        class="relative"
        :aria-current="selected === r.spanRef ? 'true' : undefined"
        :data-state="selected === r.spanRef ? 'selected' : undefined"
        data-testid="span-row"
        :data-span-ref="r.spanRef"
        :data-received-at="r.receivedAt"
      >
        <TableCell
          :class="CARDS_LG.cell"
          class="max-w-0 max-lg:col-span-2 max-lg:max-w-none"
        >
          <RouterLink
            :to="rowTo(r)"
            class="block truncate font-medium outline-none after:absolute after:inset-0 focus-visible:underline max-lg:whitespace-normal"
            :title="r.name"
            data-testid="span-link"
            >{{ r.name || "—" }}</RouterLink
          >
          <span
            class="block truncate text-xs text-muted-foreground"
            :title="`${r.kind} · ${r.scopeName ?? '—'}`"
            >{{ r.kind }} · {{ r.scopeName ?? "—" }}</span
          >
        </TableCell>
        <TableCell
          :class="CARDS_LG.cell"
          class="max-w-0 max-lg:col-span-2 max-lg:max-w-none"
        >
          <span class="block truncate" :title="r.serviceName ?? ''">{{
            r.serviceName ?? "—"
          }}</span>
        </TableCell>
        <TimingCell label="Received" muted>{{
          formatDateTime(r.receivedAt)
        }}</TimingCell><TimingCell label="Duration">{{
          r.durationMs === null ? "—" : formatMs(r.durationMs, MS_ELAPSED)
        }}</TimingCell>
        <TableCell :class="CARDS_LG.cell"
          ><Badge :variant="r.status === 'error' ? 'destructive' : 'soft'">{{
            spanStatusText(r.status)
          }}</Badge></TableCell
        >
        <TableCell :class="CARDS_LG.cell" class="max-lg:col-span-2">
          <span class="flex gap-3"
            ><CopyId
              icon
              :value="r.traceId"
              :label="`trace ID ${r.traceId}`"
              testid="copy-trace-id" /><CopyId
              icon
              :value="r.spanId"
              :label="`span ID ${r.spanId}`"
              testid="copy-span-id"
          /></span>
        </TableCell>
      </TableRow>
    </TableBody>
  </Table>
</template>
