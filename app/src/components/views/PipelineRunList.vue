<script setup lang="ts">
/**
 * Pipeline runs as dense rows people can read: the name is the row link; the parent and the
 * traces are secondary text; then start, duration, steps and status (icon and word). A table from
 * `md`, a card per run below, as the conversations list.
 */
import { RouterLink } from "vue-router";
import { CircleCheck, CircleX, Hourglass } from "@lucide/vue";
import type { RouteLocationRaw } from "vue-router";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { formatDateTime, formatSpan, plural } from "@/lib/format";
import {
  NOT_THROUGH_HINT,
  pipelineRunName,
  pipelineRunState,
} from "@/lib/pipeline-list";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import type { AnalyticsPipelineRunSummary as PipelineRunSummary } from "@/generated/api/types.gen";

defineProps<{
  rows: PipelineRunSummary[];
  rowTo: (row: PipelineRunSummary) => RouteLocationRaw;
}>();

const duration = (r: PipelineRunSummary): string =>
  r.open || r.endedAt === null
    ? "open"
    : (formatSpan(r.startedAt, r.endedAt) ?? "n/a");
const STATE_LOOK = {
  failed: { icon: CircleX, tone: "text-destructive" },
  open: { icon: Hourglass, tone: "text-muted-foreground" },
  ok: { icon: CircleCheck, tone: "text-success" },
};
function statusOf(r: PipelineRunSummary) {
  const state = pipelineRunState(r);
  return { ...state, ...STATE_LOOK[state.key] };
}
function secondary(r: PipelineRunSummary): string {
  const parts = [
    r.parentName === null ? null : `child of ${r.parentName}`,
    r.traceCount > 0 ? plural(r.traceCount, "trace") : null,
  ];
  return parts.filter((p) => p !== null).join(" · ");
}
</script>

<template>
  <Table
    size="dense"
    :class="CARD_TABLE"
    aria-label="Pipeline runs"
    data-testid="pipeline-list"
  >
    <TableHeader :class="CARD_HEAD">
      <TableRow>
        <TableHead class="w-[46%]">Run</TableHead>
        <TableHead>Started</TableHead>
        <TableHead>Duration</TableHead>
        <TableHead class="text-right">Steps</TableHead>
        <TableHead>Status</TableHead>
      </TableRow>
    </TableHeader>
    <TableBody :class="CARD_BODY">
      <TableRow
        v-for="r in rows"
        :key="r.ref"
        :class="CARD_ROW"
        class="relative"
        data-testid="pipeline-row"
        :data-run-ref="r.ref"
        :data-status="statusOf(r).key"
      >
        <TableCell
          :class="CARD_CELL"
          class="max-w-0 max-md:col-span-2 max-md:max-w-none"
        >
          <RouterLink
            :to="rowTo(r)"
            class="block truncate font-medium outline-none after:absolute after:inset-0 focus-visible:underline max-md:line-clamp-2 max-md:whitespace-normal"
            :class="
              pipelineRunName(r).origin === 'derived'
                ? 'text-muted-foreground'
                : ''
            "
            data-testid="pipeline-link"
          >
            <span
              data-testid="pipeline-name"
              :data-origin="pipelineRunName(r).origin"
              >{{ pipelineRunName(r).label }}</span
            >
          </RouterLink>
          <span
            v-if="secondary(r) !== ''"
            class="block truncate text-xs text-muted-foreground"
            data-testid="pipeline-secondary"
            >{{ secondary(r) }}</span
          >
        </TableCell>
        <TableCell
          :class="[CARD_CELL, CARD_LABELLED]"
          class="text-muted-foreground tabular-nums"
          data-label="Started"
          >{{ formatDateTime(r.startedAt) }}</TableCell
        >
        <TableCell
          :class="[CARD_CELL, CARD_LABELLED]"
          class="text-muted-foreground tabular-nums"
          data-label="Duration"
          >{{ duration(r) }}</TableCell
        >
        <TableCell
          :class="[CARD_CELL, CARD_LABELLED]"
          class="text-right tabular-nums"
          data-label="Steps"
          >{{ r.stepCount }}</TableCell
        >
        <TableCell :class="CARD_CELL" class="max-md:col-span-2">
          <span
            :class="['inline-flex items-center gap-1', statusOf(r).tone]"
            data-testid="pipeline-status"
          >
            <component
              :is="statusOf(r).icon"
              class="size-3.5 shrink-0"
              aria-hidden="true"
            />
            {{ statusOf(r).word }}
            <span
              v-if="r.notThrough > 0"
              class="inline-flex items-center gap-0.5 text-muted-foreground"
            >
              <span class="whitespace-nowrap" data-testid="pipeline-not-through"
                >· {{ plural(r.notThrough, "input") }} did not get through</span
              ><InfoPopover
                label="inputs that did not get through"
                :text="NOT_THROUGH_HINT"
                class="relative z-10"
                testid="pipeline-not-through-info"
              />
            </span>
          </span>
        </TableCell>
      </TableRow>
    </TableBody>
  </Table>
</template>
