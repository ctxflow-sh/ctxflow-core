<script setup lang="ts">
/**
 * How many and how long, of the range, by name, in the order given. Each part carries a `data-testid` that
 * starts with `testid`: `-row`, `-coverage`, `-more`, `-empty` and the id of a row's note.
 */
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import Pulse from "@/components/views/Pulse.vue";
import ViewError from "@/components/views/ViewError.vue";
import type { AnalyticsLatency as Latency } from "@/generated/api/types.gen";
import { formatDuration } from "@/lib/overview";
import { formatCount } from "@/lib/format";

withDefaults(
  defineProps<{
    title: string;
    /** What the rows are ("Model"), over their names. */
    subject: string;
    /** What the count column counts ("Calls"). */
    countLabel?: string;
    /** What the latency of a row is over ("calls"). */
    unit?: string;
    /** The rows in the plural, for the ones not listed ("models"). */
    plural: string;
    /** Null until the read answers. */
    rows: ReadonlyArray<{
      key: string;
      name: string;
      count: number;
      /** How many units there are to measure the latency of. */
      units: number;
      latency: Latency | null;
      /** A second figure, under the count. */
      note?: { id: string; text: string };
    }> | null;
    failed: boolean;
    /** What could not be loaded. */
    what: string;
    /** Why there is no row. */
    reason?: string | null;
    /** The guide to what would measure it. */
    docsPath?: string | null;
    /** How many rows are not listed. */
    more?: number;
    testid: string;
    /** The test id of the table itself; `testid` without it. */
    tableTestid?: string;
  }>(),
  {
    countLabel: "Calls",
    unit: "calls",
    reason: null,
    docsPath: null,
    more: 0,
    tableTestid: undefined,
  },
);
defineEmits<{ retry: [] }>();

const COLUMNS = [
  { field: "minMs", label: "Min" },
  { field: "avgMs", label: "Average" },
  { field: "maxMs", label: "Max" },
  { field: "p95Ms", label: "p95" },
  { field: "p99Ms", label: "p99" },
] as const;
</script>

<template>
  <Panel>
    <template #header>
      <PanelHeader :title="title" />
    </template>
    <!-- One height while it loads, when it failed and when there is nothing to list. -->
    <ViewError
      v-if="failed"
      compact
      quiet
      class="min-h-[136px]"
      :what="what"
      @retry="$emit('retry')"
    />
    <ul v-else-if="!rows" class="min-h-[136px]" data-testid="table-placeholder">
      <li
        v-for="width in ['w-1/4', 'w-1/3', 'w-1/5']"
        :key="width"
        class="flex justify-between border-b border-border/60 px-3.5 py-2 text-[13px]"
      >
        <Pulse :class="width" />
        <Pulse class="w-2/5" />
      </li>
    </ul>
    <div
      v-else-if="rows.length === 0"
      class="flex min-h-[136px] flex-col items-center justify-center px-4 py-4 text-center text-sm text-muted-foreground"
      :data-testid="`${testid}-empty`"
    >
      <p>Not measured here.</p>
      <p v-if="reason" class="text-xs">{{ reason }}.</p>
      <a
        v-if="docsPath"
        :href="docsPath"
        target="_blank"
        rel="noopener noreferrer"
        class="text-xs text-primary underline underline-offset-2"
        data-testid="doc-link"
        >guide</a
      >
    </div>
    <div v-else class="min-h-[136px]">
      <div
        class="@container overflow-x-auto outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset"
        role="region"
        :aria-label="`Latency ${title.toLowerCase()}`"
        tabindex="0"
      >
        <table
          class="w-full min-w-[520px] text-[13px]"
          :data-testid="tableTestid ?? testid"
        >
          <thead>
            <tr class="border-b border-border text-muted-foreground">
              <th
                scope="col"
                class="sticky left-0 bg-background px-3.5 py-2 text-left font-medium"
              >
                {{ subject }}
              </th>
              <th
                v-for="label in [countLabel, ...COLUMNS.map((c) => c.label)]"
                :key="label"
                scope="col"
                class="px-2.5 py-2 text-right font-medium last:pr-3.5"
              >
                {{ label }}
              </th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="r in rows"
              :key="r.key"
              class="border-b border-border/60"
              :data-testid="`${testid}-row`"
            >
              <th
                scope="row"
                class="sticky left-0 bg-background px-3.5 py-1.5 text-left font-normal"
              >
                <!-- The column stays on screen: a long name breaks before it covers the figures. -->
                <div class="w-max max-w-[40cqw]">
                  <code class="text-xs wrap-break-word">{{ r.name }}</code>
                  <span
                    v-if="r.latency && r.latency.measured < r.units"
                    class="block text-xs text-muted-foreground"
                    :data-testid="`${testid}-coverage`"
                    >Latency from {{ formatCount(r.latency.measured) }} of
                    {{ formatCount(r.units) }} {{ unit }}</span
                  >
                </div>
              </th>
              <td class="px-2.5 py-1.5 text-right tabular-nums">
                {{ formatCount(r.count) }}
                <span
                  v-if="r.note"
                  class="block text-xs whitespace-nowrap text-muted-foreground"
                  :data-testid="`${testid}-${r.note.id}`"
                  >{{ r.note.text }}</span
                >
              </td>
              <td
                v-for="c in COLUMNS"
                :key="c.field"
                class="px-2.5 py-1.5 text-right whitespace-nowrap tabular-nums last:pr-3.5"
              >
                {{ r.latency ? formatDuration(r.latency[c.field]) : "—" }}
              </td>
            </tr>
          </tbody>
        </table>
      </div>
      <p
        v-if="more"
        class="px-3.5 py-1.5 text-xs text-muted-foreground"
        :data-testid="`${testid}-more`"
      >
        {{ formatCount(more) }} more {{ plural }} are not listed.
      </p>
    </div>
  </Panel>
</template>
