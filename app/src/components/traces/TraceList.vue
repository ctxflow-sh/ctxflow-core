<script setup lang="ts">
/**
 * Received traces as dense rows: the name is the row link (it opens the trace in the split of the
 * explorer); service, received time, duration and counts follow. A table from `md`, a card per
 * trace below. The open trace is the row marked `aria-current`.
 */
import { RouterLink, type RouteLocationRaw } from "vue-router";
import TimingCell from "@/components/traces/TimingCell.vue";
import { formatDateTime } from "@/lib/format";
import SortedHead from "@/components/traces/SortedHead.vue";
import CopyIdButton from "@/components/traces/CopyIdButton.vue";
import { TRACE_SORT_OPTIONS, type TraceSummary } from "#shared/trace-read";
import { Badge } from "@/components/ui/badge";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";

defineProps<{
  sort: string;
  /** The window is longer than the sorts that no index serves accept. */
  longWindow: boolean;
  rows: TraceSummary[];
  /** Where a row leads: the explorer with this trace open. */
  rowTo: (row: TraceSummary) => RouteLocationRaw;
  /** Ref of the trace open in the split. */
  selected?: string;
}>();
/** A span name other than the title, shown under it. */
const otherName = (row: TraceSummary) =>
  row.spanNames.find((n) => n !== row.name);
defineEmits<{ sort: [value: string] }>();
const COLUMNS = [
  { field: "name", class: "w-[40%]" },
  { field: "service", class: "" },
  { field: "received", class: "" },
  { field: "duration", class: "" },
  { field: "spans", class: "text-right" },
  { field: "errors", class: "text-right" },
] as const;
</script>
<template>
  <Table
    size="dense"
    :class="CARD_TABLE"
    aria-label="Traces"
    data-testid="trace-list"
  >
    <SortedHead
      type="trace"
      :columns="COLUMNS"
      :options="TRACE_SORT_OPTIONS"
      :sort="sort"
      :long-window="longWindow"
      @sort="$emit('sort', $event)"
    ></SortedHead>
    <TableBody :class="CARD_BODY">
      <TableRow
        v-for="r in rows"
        :key="r.traceRef"
        :class="CARD_ROW"
        class="relative"
        :aria-current="selected === r.traceRef ? 'true' : undefined"
        :data-state="selected === r.traceRef ? 'selected' : undefined"
        data-testid="trace-row"
        :data-trace-ref="r.traceRef"
        :data-received-at="r.lastReceivedAt"
      >
        <TableCell
          :class="CARD_CELL"
          class="max-w-0 min-w-36 max-md:col-span-2 max-md:max-w-none"
        >
          <RouterLink
            :to="rowTo(r)"
            class="block min-w-0 truncate font-medium outline-none after:absolute after:inset-0 focus-visible:underline max-md:whitespace-normal"
            :title="r.name"
            data-testid="trace-link"
            >{{ r.name }}</RouterLink
          >
          <div class="flex min-w-0 items-center gap-2">
            <Badge variant="soft" class="shrink-0">Observed</Badge
            ><Badge v-if="r.errorCount" variant="destructive" class="shrink-0"
              >Error</Badge
            ><CopyIdButton kind="trace" :value="r.traceId" />
            <span
              v-if="otherName(r)"
              class="min-w-0 truncate text-xs text-muted-foreground"
              :title="otherName(r)"
              >{{ otherName(r) }}</span
            >
          </div>
        </TableCell>
        <TableCell
          :class="CARD_CELL"
          class="max-w-0 max-md:col-span-2 max-md:max-w-none"
        >
          <span
            class="block truncate"
            :title="r.serviceNames.slice(0, 2).join(', ')"
            >{{ r.serviceNames.slice(0, 2).join(", ") || "—" }}</span
          >
        </TableCell>
        <TimingCell label="Received" muted>{{
          formatDateTime(r.lastReceivedAt)
        }}</TimingCell><TimingCell label="Duration">{{
          r.durationMs === null ? "—" : `${r.durationMs.toFixed(2)} ms`
        }}</TimingCell>
        <TableCell
          :class="[CARD_CELL, CARD_LABELLED]"
          class="text-right tabular-nums"
          data-label="Spans"
          >{{ r.spanCount }}</TableCell
        >
        <TableCell
          :class="[CARD_CELL, CARD_LABELLED]"
          class="text-right tabular-nums"
          data-label="Errors"
          >{{ r.errorCount }}</TableCell
        >
      </TableRow>
    </TableBody>
  </Table>
</template>
