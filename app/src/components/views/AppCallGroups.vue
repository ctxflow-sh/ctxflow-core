<script setup lang="ts">
/**
 * App traffic grouped by service, protocol, host and template: calls, reads,
 * writes, unknown, errors, median and p95. A group opens into its calls, with the transport of each folded under it; transport that no call carries is a group of its own. The template shows
 * "derived" when it was guessed from the path. A table from `md`; a card per group below.
 */

import { ref, useId } from "vue";
import { ChevronRight } from "@lucide/vue";
import type { AppCallGroup, AppCallsPage } from "#shared/data-views";
import AppCallGroupCalls from "@/components/views/AppCallGroupCalls.vue";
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
import { formatStat } from "@/lib/turn-view";

defineProps<{ page: AppCallsPage; environmentId: string }>();

const PROTOCOL_LABEL: Record<AppCallGroup["protocol"], string> = {
  http: "HTTP",
  db: "Database",
  mcp: "MCP",
};

/** The keys that are the identity of a group. */
function keyOf(g: AppCallGroup): string {
  return JSON.stringify([
    g.serviceName,
    g.protocol,
    g.host,
    g.targetTemplate,
    g.transport,
  ]);
}

/** A read, write or unknown count; a transport group has none (not applicable). */
function countOf(n: number | null): string {
  return n === null ? "n/a" : String(n);
}

const TRANSPORT_LABEL = {
  model: "Model transport",
  mcp: "MCP transport",
} as const;

/** What the group is: its protocol, or the transport that no listed call carries. */
function kindOf(g: AppCallGroup): string {
  return g.transport === null
    ? PROTOCOL_LABEL[g.protocol]
    : `${TRANSPORT_LABEL[g.transport]} · ${PROTOCOL_LABEL[g.protocol]}`;
}

/** Host and template of a group: `/customers/{id} · api.example.com`; an MCP call names its server first. */
function destinationOf(g: AppCallGroup): string {
  const parts =
    g.protocol === "mcp"
      ? [g.host, g.targetTemplate]
      : [g.targetTemplate, g.host];
  return parts.filter((p) => p !== null && p !== "").join(" · ");
}

const open = ref(new Set<string>());
function toggle(g: AppCallGroup): void {
  const next = new Set(open.value);
  const key = keyOf(g);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  open.value = next;
}
const uid = useId();
const detailId = (i: number): string => `app-call-detail-${uid}-${i}`;
</script>

<template>
  <div class="rounded-lg border border-border bg-card">
    <Table :class="CARD_TABLE" data-testid="app-calls-table">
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
        <template v-for="(g, i) in page.items" :key="keyOf(g)">
          <TableRow
            :class="CARD_ROW"
            class="align-top"
            data-testid="app-call-group"
            :data-protocol="g.protocol"
            :data-transport="g.transport ?? ''"
            :data-service="g.serviceName ?? ''"
            :data-host="g.host ?? ''"
            :data-template="g.targetTemplate ?? ''"
          >
            <TableCell :class="CARD_CELL" data-testid="app-call-service">
              <button
                type="button"
                class="inline-flex items-center gap-1.5 text-left outline-none focus-visible:underline"
                :aria-expanded="open.has(keyOf(g))"
                :aria-controls="detailId(i)"
                data-testid="app-call-toggle"
                @click="toggle(g)"
              >
                <ChevronRight
                  :class="[
                    'size-4 shrink-0 text-muted-foreground transition-transform',
                    open.has(keyOf(g)) ? 'rotate-90' : '',
                  ]"
                  aria-hidden="true"
                />
                <span v-if="g.serviceName !== null">{{ g.serviceName }}</span>
                <span v-else class="font-mono text-xs">none</span>
              </button>
            </TableCell>
            <TableCell :class="CARD_CELL" class="max-md:row-start-2">
              <span
                class="text-xs text-muted-foreground"
                data-testid="app-call-protocol"
                >{{ kindOf(g) }}</span
              >
              <span
                class="[overflow-wrap:anywhere]"
                data-testid="app-call-destination"
              >
                {{ destinationOf(g) }}</span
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
              >{{ countOf(g.reads) }}</TableCell
            >
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="text-right tabular-nums"
              data-label="Writes"
              data-testid="app-call-writes"
              >{{ countOf(g.writes) }}</TableCell
            >
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="text-right tabular-nums"
              data-label="Unknown"
              data-testid="app-call-unknown"
              >{{ countOf(g.unknown) }}</TableCell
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
          <TableRow
            v-if="open.has(keyOf(g))"
            :id="detailId(i)"
            class="bg-muted/30 hover:bg-muted/30 max-md:block max-md:px-4 max-md:py-2"
            data-testid="app-call-detail"
          >
            <TableCell
              colspan="9"
              class="whitespace-normal max-md:block max-md:p-0"
            >
              <AppCallGroupCalls
                :group="g"
                :window="page.window"
                :environment-id="environmentId"
              />
            </TableCell>
          </TableRow>
        </template>
      </TableBody>
    </Table>
  </div>
</template>
