<script setup lang="ts">
/**
 * Received spans as dense rows: the name is the row link (it opens the span's trace in the split of
 * the explorer with the span selected); service, received time, duration and status follow. A table
 * from `md`, a card per span below.
 */
import { RouterLink, type RouteLocationRaw } from "vue-router";
import TimingCell from "@/components/traces/TimingCell.vue";
import { formatDateTime } from "@/lib/format";
import SortedHead from "@/components/traces/SortedHead.vue";
import CopyIdButton from "@/components/traces/CopyIdButton.vue";
import { SPAN_SORT_OPTIONS, type SpanSummary } from "#shared/trace-read";
import { Badge } from "@/components/ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableRow,
} from "@/components/ui/table";
import { CARD_BODY, CARD_CELL, CARD_ROW, CARD_TABLE } from "@/lib/table-cards";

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
  { field: "name", class: "w-[38%]" },
  { field: "service", class: "" },
  { field: "received", class: "" },
  { field: "duration", class: "" },
  { field: "status", class: "" },
] as const;
</script>
<template>
  <Table
    size="dense"
    :class="CARD_TABLE"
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
    <TableBody :class="CARD_BODY">
      <TableRow
        v-for="r in rows"
        :key="r.spanRef"
        :class="CARD_ROW"
        class="relative"
        :aria-current="selected === r.spanRef ? 'true' : undefined"
        :data-state="selected === r.spanRef ? 'selected' : undefined"
        data-testid="span-row"
        :data-span-ref="r.spanRef"
        :data-received-at="r.receivedAt"
      >
        <TableCell
          :class="CARD_CELL"
          class="max-w-0 max-md:col-span-2 max-md:max-w-none"
        >
          <RouterLink
            :to="rowTo(r)"
            class="block truncate font-medium outline-none after:absolute after:inset-0 focus-visible:underline max-md:whitespace-normal"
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
          :class="CARD_CELL"
          class="max-w-0 max-md:col-span-2 max-md:max-w-none"
        >
          <span class="block truncate" :title="r.serviceName ?? ''">{{
            r.serviceName ?? "—"
          }}</span>
        </TableCell>
        <TimingCell label="Received" muted>{{
          formatDateTime(r.receivedAt)
        }}</TimingCell><TimingCell label="Duration">{{
          r.durationMs === null ? "—" : `${r.durationMs.toFixed(2)} ms`
        }}</TimingCell>
        <TableCell :class="CARD_CELL"
          ><Badge :variant="r.status === 'error' ? 'destructive' : 'soft'">{{
            r.status
          }}</Badge></TableCell
        >
        <TableCell :class="CARD_CELL" class="max-md:col-span-2">
          <span class="flex gap-3"
            ><CopyIdButton kind="trace" :value="r.traceId" /><CopyIdButton
              kind="span"
              :value="r.spanId"
          /></span>
        </TableCell>
      </TableRow>
    </TableBody>
  </Table>
</template>
