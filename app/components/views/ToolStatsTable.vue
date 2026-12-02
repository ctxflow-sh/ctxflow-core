<script setup lang="ts">
/**
 * Tools of the window one by one (6-2, AC9): calls, how many read, wrote or did something
 * `unknown`, median and p95 duration, and the endpoints and tables each one reached behind a fold.
 * The tool without a name is one row, "Unnamed tool". A table from `md`; a card per tool below.
 */
import type { ToolStatsPage } from "#shared/actions";
import { Badge } from "@/components/ui/badge";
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
import { formatStat, targetText, toolLabel } from "@/lib/turn-view";

defineProps<{ page: ToolStatsPage }>();
</script>

<template>
  <div class="rounded-lg border border-border bg-card">
    <Table :class="CARD_TABLE" data-testid="tool-stats-table">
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
          :class="CARD_ROW"
          class="align-top"
          data-testid="tool-stats-row"
          :data-tool="t.toolName"
        >
          <TableCell :class="CARD_CELL" class="max-md:col-span-2">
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
                  v-for="(d, i) in t.targets"
                  :key="i"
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
