<script setup lang="ts">
/**
 * Tools of the window one by one: calls, how many read, wrote or did something
 * `unknown`, median and p95 duration, and the endpoints and tables each one reached behind a fold.
 * The tool without a name is one row, "Unnamed tool". A table from `md`; a card per tool below.
 */
import { useQueryClient } from "@tanstack/vue-query";
import { ref, watch } from "vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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
  TIGHT,
} from "@/lib/table-cards";
import { formatStat, targetText, toolLabel } from "@/lib/operation-text";
import { listToolTargetsOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type {
  AnalyticsToolStatsPageBody as ToolStatsPage,
  AnalyticsToolTargetBody as ToolTarget,
} from "@/generated/api/types.gen";

const props = defineProps<{
  page: ToolStatsPage;
  environmentId: string;
  /** The tool a link points at; empty for none. */
  linked?: string;
}>();
/** The linked row is brought into view when it shows up. */
const vReveal = {
  mounted: (el: Element) => el.scrollIntoView({ block: "center" }),
};
const queryClient = useQueryClient();

/** The destinations of a tool read past the ones the page embeds (none is out of reach). */
const more = ref(
  new Map<string, { items: ToolTarget[]; failed: boolean; loading: boolean }>(),
);
/** Number of the response the folds belong to: an answer asked for another one is dropped. */
let asked = 0;
// The window object is the one of the response: a new response (range, refresh) starts the folds again.
watch(
  () => props.page.window,
  () => {
    asked++;
    more.value = new Map();
  },
);

/** Identity of a destination line: what makes it distinct in the list the API returns. */
function targetKey(d: ToolTarget): string {
  return [d.protocol, d.method, d.host, d.system, d.target, d.templateDerived]
    .map(String)
    .join("\u0000");
}

/** The destinations of a tool shown so far: the embedded ones and the pages read after them. */
function shownTargets(t: ToolStatsPage["items"][number]): ToolTarget[] {
  return [...t.targets, ...(more.value.get(t.toolName)?.items ?? [])];
}

/** Reads the next page of destinations of a tool, from where the shown ones end. */
async function loadMore(t: ToolStatsPage["items"][number]): Promise<void> {
  const state = more.value.get(t.toolName) ?? {
    items: [],
    failed: false,
    loading: false,
  };
  if (state.loading) return;
  const turn = asked;
  more.value = new Map(more.value).set(t.toolName, {
    ...state,
    failed: false,
    loading: true,
  });
  try {
    const next = await queryClient.query({
      ...listToolTargetsOptions({
        path: { environmentId: props.environmentId },
        query: {
          from: props.page.window.from,
          to: props.page.window.to,
          toolName: t.toolName,
          offset: t.targets.length + state.items.length,
        },
      }),
      staleTime: 0,
    });
    if (turn !== asked) return;
    more.value = new Map(more.value).set(t.toolName, {
      items: [...state.items, ...next.items],
      failed: false,
      loading: false,
    });
  } catch {
    if (turn !== asked) return;
    more.value = new Map(more.value).set(t.toolName, {
      ...state,
      failed: true,
      loading: false,
    });
  }
}
</script>

<template>
  <div>
    <Table
      size="dense"
      :class="[CARD_TABLE, TIGHT]"
      data-testid="tool-stats-table"
    >
      <TableHeader :class="CARD_HEAD">
        <TableRow>
          <TableHead>Tool</TableHead>
          <TableHead class="text-right">Calls</TableHead>
          <TableHead class="text-right">Failed</TableHead>
          <TableHead class="text-right">Reads</TableHead>
          <TableHead class="text-right">Writes</TableHead>
          <TableHead class="text-right">Unknown</TableHead>
          <TableHead class="text-right">Median</TableHead>
          <TableHead class="text-right">p95</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody :class="CARD_BODY">
        <TableRow
          v-for="t in page.items"
          :key="t.toolName"
          :class="[CARD_ROW, t.toolName === linked && 'bg-accent']"
          class="align-top"
          :aria-current="t.toolName === linked ? 'true' : undefined"
          data-testid="tool-stats-row"
          :data-tool="t.toolName"
        >
          <TableCell :class="CARD_CELL" class="max-md:col-span-2">
            <span v-if="t.toolName === linked" v-reveal class="sr-only"
              >Linked tool:
            </span>
            <span class="font-mono text-[13px]" data-testid="tool-stats-name">{{
              toolLabel(t.toolName)
            }}</span>
            <details
              v-if="t.targets.length > 0"
              class="mt-1 text-xs text-muted-foreground"
              data-testid="tool-stats-targets"
            >
              <summary class="cursor-pointer">
                {{ t.targetCount }}
                {{ t.targetCount === 1 ? "destination" : "destinations" }}
              </summary>
              <ul class="mt-1 flex flex-col gap-1">
                <li
                  v-for="d in shownTargets(t)"
                  :key="targetKey(d)"
                  class="flex flex-wrap items-baseline gap-x-2"
                  data-testid="tool-stats-target"
                  :data-protocol="d.protocol"
                  :data-access="d.access"
                >
                  <span class="[overflow-wrap:anywhere] text-foreground">{{
                    targetText(d)
                  }}</span>
                  <span v-if="d.templateDerived">derived</span>
                  <span class="tabular-nums"
                    >{{ d.calls }} {{ d.calls === 1 ? "call" : "calls" }}</span
                  >
                  <Badge
                    v-if="d.access === 'write'"
                    variant="outline"
                    data-access="write"
                    >write</Badge
                  >
                  <span v-else>{{ d.access }}</span>
                </li>
              </ul>
              <div
                v-if="shownTargets(t).length < t.targetCount"
                class="mt-1 flex flex-wrap items-center gap-2"
              >
                <Button
                  variant="outline"
                  size="sm"
                  :disabled="more.get(t.toolName)?.loading === true"
                  data-testid="tool-stats-targets-more"
                  @click="loadMore(t)"
                >
                  Show more destinations
                </Button>
                <span
                  class="tabular-nums"
                  data-testid="tool-stats-targets-count"
                  >{{ shownTargets(t).length }} of {{ t.targetCount }}</span
                >
                <span
                  v-if="more.get(t.toolName)?.failed"
                  class="text-destructive"
                  data-testid="tool-stats-targets-error"
                  >The destinations could not be loaded.</span
                >
              </div>
            </details>
          </TableCell>
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-right tabular-nums"
            data-label="Calls"
            data-testid="tool-stats-calls"
            >{{ t.calls }}</TableCell
          >
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            :data-failed="t.failures > 0"
            class="text-right tabular-nums data-[failed=true]:text-destructive"
            data-label="Failed"
            data-testid="tool-stats-failures"
            >{{ t.failures }}</TableCell
          >
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-right tabular-nums"
            data-label="Reads"
            data-testid="tool-stats-reads"
            >{{ t.reads }}</TableCell
          >
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-right tabular-nums"
            data-label="Writes"
            data-testid="tool-stats-writes"
            >{{ t.writes }}</TableCell
          >
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-right tabular-nums"
            data-label="Unknown"
            data-testid="tool-stats-unknown"
            >{{ t.unknown }}</TableCell
          >
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-right text-muted-foreground tabular-nums"
            data-label="Median"
            data-testid="tool-stats-median"
            >{{ formatStat(t.duration.medianMs) }}</TableCell
          >
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-right text-muted-foreground tabular-nums"
            data-label="p95"
            data-testid="tool-stats-p95"
            >{{ formatStat(t.duration.p95Ms) }}</TableCell
          >
        </TableRow>
      </TableBody>
    </Table>
  </div>
</template>
