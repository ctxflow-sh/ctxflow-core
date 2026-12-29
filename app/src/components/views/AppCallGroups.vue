<script setup lang="ts">
/**
 * App traffic grouped by service, protocol, host and template: calls, reads,
 * writes, unknown, errors, median and p95. A group is selectable: the page opens its calls in a panel. Transport that no call carries is a group of its own. The template shows
 * "derived" when it was guessed from the path. A table from `md`; a card per group below.
 */

import { ChevronRight } from "@lucide/vue";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  countText,
  groupKey,
  groupDestination,
  groupKind,
} from "@/lib/app-call-group";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import { formatStat } from "@/lib/operation-text";
import type {
  AnalyticsAppCallGroup as AppCallGroup,
  AnalyticsAppCallsPage as AppCallsPage,
} from "@/generated/api/types.gen";

defineProps<{
  page: AppCallsPage;
  /** `groupKey` of the selected group; null when none is. */
  selected: string | null;
}>();
defineEmits<{ select: [group: AppCallGroup] }>();
</script>

<template>
  <div>
    <Table size="dense" :class="CARD_TABLE" data-testid="app-calls-table">
      <TableHeader :class="CARD_HEAD">
        <TableRow>
          <TableHead>Service</TableHead>
          <TableHead>Destination</TableHead>
          <TableHead class="text-right">Calls</TableHead>
          <TableHead class="text-right">Reads</TableHead>
          <TableHead class="text-right">Writes</TableHead>
          <TableHead class="text-right">Unknown</TableHead>
          <TableHead class="text-right">Errors</TableHead>
          <TableHead class="text-right">Median</TableHead>
          <TableHead class="text-right">p95</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody :class="CARD_BODY">
        <template v-for="g in page.items" :key="groupKey(g)">
          <TableRow
            :class="CARD_ROW"
            class="cursor-pointer align-top"
            :data-state="selected === groupKey(g) ? 'selected' : undefined"
            data-testid="app-call-group"
            :data-protocol="g.protocol"
            :data-transport="g.transport ?? ''"
            :data-service="g.serviceName ?? ''"
            :data-host="g.host ?? ''"
            :data-template="g.targetTemplate ?? ''"
            @click="$emit('select', g)"
          >
            <TableCell :class="CARD_CELL" data-testid="app-call-service">
              <button
                type="button"
                class="inline-flex items-center gap-1.5 text-left outline-none focus-visible:underline"
                :aria-pressed="selected === groupKey(g)"
                data-testid="app-call-toggle"
                @click.stop="$emit('select', g)"
              >
                <ChevronRight
                  class="size-4 shrink-0 text-muted-foreground"
                  aria-hidden="true"
                />
                <span v-if="g.serviceName !== null">{{ g.serviceName }}</span>
                <span v-else class="font-mono text-xs">none</span>
              </button>
            </TableCell>
            <TableCell :class="CARD_CELL" class="max-md:row-start-2">
              <span
                class="mr-1.5 text-xs text-muted-foreground"
                data-testid="app-call-protocol"
                >{{ groupKind(g) }}</span
              >
              <span
                class="[overflow-wrap:anywhere]"
                data-testid="app-call-destination"
              >
                {{ groupDestination(g) }}</span
              >
              <span
                v-if="g.templateDerived"
                class="text-xs text-muted-foreground"
                data-testid="app-call-derived"
              >
                derived</span
              >
            </TableCell>
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="text-right tabular-nums"
              data-label="Calls"
              data-testid="app-call-calls"
              >{{ g.calls }}</TableCell
            >
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="text-right tabular-nums"
              data-label="Reads"
              data-testid="app-call-reads"
              >{{ countText(g.reads) }}</TableCell
            >
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="text-right tabular-nums"
              data-label="Writes"
              data-testid="app-call-writes"
              >{{ countText(g.writes) }}</TableCell
            >
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="text-right tabular-nums"
              data-label="Unknown"
              data-testid="app-call-unknown"
              >{{ countText(g.unknown) }}</TableCell
            >
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              :data-failed="g.errors > 0"
              class="text-right tabular-nums data-[failed=true]:text-destructive"
              data-label="Errors"
              data-testid="app-call-errors"
              >{{ g.errors }}</TableCell
            >
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="text-right text-muted-foreground tabular-nums"
              data-label="Median"
              data-testid="app-call-median"
              >{{ formatStat(g.medianMs) }}</TableCell
            >
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="text-right text-muted-foreground tabular-nums"
              data-label="p95"
              data-testid="app-call-p95"
              >{{ formatStat(g.p95Ms) }}</TableCell
            >
          </TableRow>
        </template>
      </TableBody>
    </Table>
  </div>
</template>
