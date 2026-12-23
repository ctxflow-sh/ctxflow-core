<script setup lang="ts">
/**
 * What each step between the search and the model left out: one row per step and reason of one
 * `getSelectionSteps` page. A table from `md`; a card per row below it.
 */
import { computed } from "vue";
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
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import WindowNote from "@/components/views/WindowNote.vue";
import { formatRatio, plural } from "@/lib/format";
import type {
  AnalyticsSelectionStepRow as StepRow,
  AnalyticsSelectionStepsBody as SelectionSteps,
} from "@/generated/api/types.gen";

const TITLE = "Discarded before the model";

const props = defineProps<{
  data: SelectionSteps;
  /** Says that the figures cover less than the range picked. */
  note?: string | null;
  /** Page above the current one exists (the cursor trail is the page's). */
  hasNewer?: boolean;
  /** A page is on its way (the pagination shows it). */
  busy?: boolean;
}>();
defineEmits<{ newer: []; older: [] }>();

const NUMBER = new Intl.NumberFormat("en-US");
const count = (n: number): string => NUMBER.format(n);
const list = computed(() => props.data.result.value);
const rowKey = (r: StepRow): string => `${r.step}\u0000${r.reason ?? ""}`;

/** Whether any call of the row is in Received, Discarded and Rate. */
const counted = (r: StepRow): boolean =>
  r.calls > r.callsWithoutInput + r.callsWithoutOutput;

/** What the rows of this page leave out of their figures, one sentence per row and cause. */
const notes = computed(() =>
  (list.value?.items ?? []).flatMap((r) => {
    const name = `${r.step} (${r.reason ?? "reason not given"})`;
    const unreported = (n: number, what: string): string =>
      `${name}: ${plural(n, "call")} did not report all that ${n === 1 ? "it" : "they"} ${what} and ${n === 1 ? "is" : "are"} not in Received, Discarded or Rate.`;
    return [
      ...(r.callsWithoutInput > 0
        ? [unreported(r.callsWithoutInput, "received")]
        : []),
      ...(r.callsWithoutOutput > 0
        ? [unreported(r.callsWithoutOutput, "kept")]
        : []),
      ...(r.failedCalls > 0
        ? [`${name}: ${plural(r.failedCalls, "failed call")}, counted apart.`]
        : []),
    ];
  }),
);
</script>

<template>
  <KpiStrip v-if="data.result.status === 'unavailable'" :cols="1">
    <KpiTile
      :title="TITLE"
      :unavailable="{ reason: data.result.reason }"
      show-reason
      :unlocked-by="data.result.unlockedBy"
      :docs-path="data.result.docsPath"
      testid="selection-steps"
    >
      <template #note>
        <WindowNote :note="note ?? null" class="mt-2" />
      </template>
    </KpiTile>
  </KpiStrip>
  <Panel v-else data-testid="selection-steps">
    <template #header><PanelHeader :title="TITLE" /></template>
    <WindowNote :note="note ?? null" class="mx-3 mt-3" />
    <p class="px-3.5 py-2 text-xs text-muted-foreground">
      Items each step received and did not pass on, highest rate first.
    </p>
    <Table size="dense" :class="CARD_TABLE" data-testid="selection-table">
      <TableHeader :class="CARD_HEAD">
        <TableRow>
          <TableHead>Step</TableHead>
          <TableHead>Reason</TableHead>
          <TableHead class="text-right">Calls</TableHead>
          <TableHead class="text-right">Received</TableHead>
          <TableHead class="text-right">Discarded</TableHead>
          <TableHead class="text-right">Rate</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody :class="CARD_BODY">
        <TableRow
          v-for="r in list?.items ?? []"
          :key="rowKey(r)"
          :class="CARD_ROW"
          data-testid="selection-step"
          :data-step="r.step"
          :data-reason="r.reason ?? undefined"
        >
          <TableCell
            :class="CARD_CELL"
            class="font-medium whitespace-normal [overflow-wrap:anywhere] max-md:col-span-2"
            data-testid="selection-step-name"
            >{{ r.step }}</TableCell
          >
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="whitespace-normal text-muted-foreground [overflow-wrap:anywhere] max-md:col-span-2"
            data-label="Reason"
            data-testid="selection-step-reason"
            >{{ r.reason ?? "not given" }}</TableCell
          >
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-right tabular-nums"
            data-label="Calls"
            data-testid="selection-step-calls"
            >{{ count(r.calls) }}</TableCell
          >
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-right tabular-nums"
            data-label="Received"
            data-testid="selection-step-received"
          >
            <template v-if="counted(r)">{{ count(r.received) }}</template>
            <template v-else>
              <span aria-hidden="true">—</span>
              <span class="sr-only">Not known</span>
            </template>
          </TableCell>
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-right tabular-nums"
            data-label="Discarded"
            data-testid="selection-step-discarded"
          >
            <template v-if="counted(r)">{{ count(r.discarded) }}</template>
            <template v-else>
              <span aria-hidden="true">—</span>
              <span class="sr-only">Not known</span>
            </template>
          </TableCell>
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-right tabular-nums"
            data-label="Rate"
          >
            <span
              class="inline-flex items-center justify-end gap-2.5 align-middle"
              data-testid="selection-step-rate"
            >
              <template v-if="r.rate !== null">
                <span
                  class="h-1 w-24 overflow-hidden rounded-full bg-muted max-lg:hidden"
                  aria-hidden="true"
                >
                  <span
                    class="block h-full bg-primary"
                    :style="{ width: `${r.rate * 100}%` }"
                  />
                </span>
                <span class="w-12">{{ formatRatio(r.rate) }}</span>
              </template>
              <template v-else>
                <span aria-hidden="true">—</span>
                <span class="sr-only">None</span>
              </template>
            </span>
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>
    <ul
      v-if="notes.length > 0"
      class="border-t border-border bg-muted/40 px-3.5 py-2 text-xs text-muted-foreground [overflow-wrap:anywhere]"
      data-testid="selection-notes"
    >
      <li v-for="(n, i) in notes" :key="i">{{ n }}</li>
    </ul>
    <PaginationBar
      v-if="list && (list.nextCursor !== null || hasNewer)"
      docked
      :busy="busy"
      :shown="list.items.length"
      :has-newer="hasNewer"
      :has-older="list.nextCursor !== null"
      noun="rows"
      order="highest rate first"
      @newer="$emit('newer')"
      @older="$emit('older')"
    />
  </Panel>
</template>
