<script setup lang="ts">
/** Index view: renders one `IndexHealth` response (health of the index the agents retrieve from). */

import { computed } from "vue";
import { Database } from "@lucide/vue";
import { appliedRangeText } from "@/lib/range";
import DataFigure from "@/components/views/DataFigure.vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import StatusChip from "@/components/views/StatusChip.vue";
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
  formatDateTime,
  formatRatio,
  formatSeconds,
  OBSERVER_LEVEL_LABEL,
} from "@/lib/format";
import { viewStateOf } from "@/lib/data-views";
import type {
  AnalyticsDailyChange as DailyChange,
  AnalyticsIndexHealthBody as IndexHealth,
} from "@/generated/api/types.gen";

const props = defineProps<{ data: IndexHealth }>();
/** A lag in words; "not measured" while no change was measured (never a 0). */
const lagText = (seconds: number | null): string =>
  seconds === null ? "not measured" : formatSeconds(seconds);
const state = computed(() => viewStateOf(props.data));

/** The three change types of the daily chart: label, bar colour and legend swatch (theme tokens). */
const CHANGE_TYPES = [
  { key: "inserts", label: "Inserts", swatch: "bg-primary" },
  { key: "updates", label: "Updates", swatch: "bg-warning" },
  { key: "deletes", label: "Deletes", swatch: "bg-destructive" },
] as const;

/** The change types a day has at least one change of. */
const typesOf = (d: DailyChange) => CHANGE_TYPES.filter((c) => d[c.key] > 0);

/** Changes of the whole series by type. */
const typeTotals = computed(() => {
  const days = props.data.daily.value?.days ?? [];
  return CHANGE_TYPES.map((t) => ({
    ...t,
    total: days.reduce((sum, d) => sum + d[t.key], 0),
  }));
});
const baselineTotal = computed(() =>
  baselineDays.value.reduce((sum, d) => sum + d.baselines, 0),
);

/** Share of the bar height of a day's segment; the bar itself is scaled to the peak of the series. */
const segmentHeight = (count: number, total: number): string =>
  `${total > 0 ? (count / total) * 100 : 0}%`;
const barHeight = (total: number, peak: number): string =>
  `${peak > 0 ? (total / peak) * 100 : 0}%`;

/** Figures that are not measured go to one short strip; a measured or partial one keeps its panel. */
const stabilityMissing = computed(
  () => props.data.idStability.status === "unavailable",
);
const lagMissing = computed(() => props.data.lag.status === "unavailable");
const missing = computed(() => [
  ...(stabilityMissing.value
    ? [
        {
          key: "stability",
          label: "ID stability",
          definition:
            "Of the chunks of a source version re-ingested unchanged, how many kept their chunk_id.",
          figure: props.data.idStability,
        },
      ]
    : []),
  ...(lagMissing.value
    ? [
        {
          key: "lag",
          label: "Lag",
          definition:
            "Time from a source change to the first index event that carries its source_hash. Resync baselines do not count.",
          figure: props.data.lag,
        },
      ]
    : []),
]);

/** One day in words, for the tooltip of a bar. */
const dayText = (d: DailyChange): string => {
  const base = `${d.day}: ${d.inserts} inserts, ${d.updates} updates, ${d.deletes} deletes`;
  return d.baselines > 0
    ? `${base}; ${d.baselines} baselines (not changes)`
    : base;
};
/** Accessible summary of the chart; the per-day values are in the hidden table next to it. */
const chartLabel = computed(() => {
  const daily = props.data.daily.value;
  if (!daily) return "";
  const totals = typeTotals.value
    .map((t) => `${t.total} ${t.label.toLowerCase()}`)
    .join(", ");
  return `Index changes per UTC day, ${appliedRangeText(daily.range)}: ${totals}; ${baselineTotal.value} baselines, not changes`;
});

const baselineDays = computed(
  () => props.data.daily.value?.days.filter((d) => d.baselines > 0) ?? [],
);
</script>

<template>
  <div class="flex flex-col" data-testid="index-health">
    <div
      class="flex flex-wrap items-center gap-2 border-b border-border px-4 py-1.5 text-xs text-muted-foreground"
      data-testid="index-as-of"
    >
      <span>As of</span>
      <span class="font-mono">{{ formatDateTime(data.asOf) }}</span>
    </div>

    <div
      v-if="state === 'empty'"
      class="m-4 border border-dashed border-border bg-muted/20 p-8 text-center"
      data-testid="index-empty"
    >
      <Database class="mx-auto mb-3 size-6 text-muted-foreground" />
      <p class="text-sm font-medium">No events in range</p>
      <p class="mt-1 text-sm text-muted-foreground">Widen the range.</p>
    </div>

    <template v-else>
      <DataFigure
        panel
        class="border-b border-border"
        label="Changes per UTC day"
        :status="data.daily.status"
        :reason="data.daily.reason"
        :unlocked-by="data.daily.unlockedBy"
        :docs-path="data.daily.docsPath"
        definition="Index events by UTC day (not your local day; the range shown is in your time zone): adds, updates and deletes together. A resync is a baseline, not a change, and is counted apart."
        testid="figure-daily"
      >
        <template v-if="data.daily.value">
          <div class="flex flex-wrap items-baseline gap-x-3 gap-y-1">
            <span
              class="text-3xl font-semibold tabular-nums"
              data-testid="daily-total"
              >{{ data.daily.value.total }}</span
            >
            <Badge
              variant="soft"
              data-testid="daily-range"
              title="The range is in your time zone; the bars are UTC days."
              >{{ appliedRangeText(data.daily.value.range) }}</Badge
            >
            <ul
              class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs"
              data-testid="daily-legend"
            >
              <li
                v-for="t in typeTotals"
                :key="t.key"
                class="flex items-center gap-1.5"
                :data-testid="`daily-total-${t.key}`"
              >
                <span
                  :class="['size-2.5 shrink-0 rounded-sm', t.swatch]"
                  aria-hidden="true"
                />
                <span class="text-muted-foreground">{{ t.label }}</span>
                <strong class="tabular-nums">{{ t.total }}</strong>
              </li>
              <li
                v-if="baselineTotal > 0"
                class="flex items-center gap-1.5 text-muted-foreground"
                data-testid="daily-baseline-total"
              >
                <span
                  class="size-1.5 shrink-0 rounded-full bg-muted-foreground"
                  aria-hidden="true"
                />
                <span>Baselines, not changes</span>
                <strong class="tabular-nums">{{ baselineTotal }}</strong>
              </li>
              <li class="text-muted-foreground">
                Stacked bottom to top: inserts, updates, deletes
              </li>
            </ul>
          </div>
          <div
            class="mt-3 flex h-40 items-end gap-0.5 border-b border-border lg:h-56"
            role="img"
            :aria-label="chartLabel"
            data-testid="daily-chart"
          >
            <div
              v-for="d in data.daily.value.days"
              :key="d.day"
              class="flex h-full min-w-0 flex-1 items-end"
              :title="dayText(d)"
              data-testid="daily-bar"
              :data-day="d.day"
            >
              <div
                class="flex w-full flex-col-reverse gap-px overflow-hidden rounded-t-sm"
                :style="{
                  height: barHeight(d.total, data.daily.value.peak),
                }"
              >
                <div
                  v-for="t in typesOf(d)"
                  :key="t.key"
                  :class="t.swatch"
                  :style="{ height: segmentHeight(d[t.key], d.total) }"
                  :data-type="t.key"
                />
              </div>
            </div>
          </div>
          <div class="flex h-2 items-center gap-0.5" aria-hidden="true">
            <span
              v-for="d in data.daily.value.days"
              :key="d.day"
              class="flex min-w-0 flex-1 justify-center"
              :data-baseline="d.baselines > 0 ? 'true' : undefined"
            >
              <span
                v-if="d.baselines > 0"
                class="size-1.5 rounded-full bg-muted-foreground"
              />
            </span>
          </div>
          <table class="sr-only" data-testid="daily-table">
            <caption>
              Index changes per UTC day
            </caption>
            <thead>
              <tr>
                <th scope="col">Day</th>
                <th scope="col">Inserts</th>
                <th scope="col">Updates</th>
                <th scope="col">Deletes</th>
                <th scope="col">Baselines (not changes)</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="d in data.daily.value.days" :key="d.day">
                <th scope="row">{{ d.day }}</th>
                <td>{{ d.inserts }}</td>
                <td>{{ d.updates }}</td>
                <td>{{ d.deletes }}</td>
                <td>{{ d.baselines }}</td>
              </tr>
            </tbody>
          </table>
          <p
            class="mt-1 flex justify-between font-mono text-[11px] text-muted-foreground"
          >
            <span>{{ data.daily.value.days[0]?.day }}</span>
            <span>{{ data.daily.value.days.at(-1)?.day }}</span>
          </p>
          <p
            v-if="baselineDays.length > 0"
            class="mt-2 flex items-center gap-1.5 text-xs text-muted-foreground"
            data-testid="daily-baselines"
          >
            <span
              class="size-1.5 shrink-0 rounded-full bg-muted-foreground"
              aria-hidden="true"
            />
            <span class="font-mono">{{
              baselineDays.map((d) => `${d.baselines} on ${d.day}`).join(", ")
            }}</span>
          </p>
        </template>
      </DataFigure>

      <DataFigure
        panel
        class="border-b border-border"
        label="Source coverage"
        :status="data.coverage.total.status"
        :reason="data.coverage.total.reason"
        :unlocked-by="data.coverage.total.unlockedBy"
        :docs-path="data.coverage.total.docsPath"
        definition="Live chunks that declare source_id and source_version, over live chunks, at the end of the range."
        testid="figure-coverage"
      >
        <template #info>
          <p
            v-for="i in data.coverage.indexes"
            :key="i.indexName"
            class="flex justify-between gap-3"
            :data-level="i.level"
            data-testid="coverage-level-row"
          >
            <span class="font-mono text-xs">{{ i.indexName }}</span>
            <span class="font-mono text-xs text-muted-foreground">{{
              OBSERVER_LEVEL_LABEL[i.level]
            }}</span>
          </p>
        </template>
        <template v-if="data.coverage.total.value">
          <p class="flex items-baseline gap-2">
            <span
              class="text-3xl font-semibold tabular-nums"
              data-testid="coverage-total-ratio"
              >{{ formatRatio(data.coverage.total.value.ratio) }}</span
            >
            <span class="text-sm text-muted-foreground tabular-nums"
              >{{ data.coverage.total.value.numerator }} /
              {{ data.coverage.total.value.denominator }}</span
            >
          </p>
          <Table class="mt-2" data-testid="coverage-by-index">
            <TableHeader>
              <TableRow>
                <TableHead>Index</TableHead>
                <TableHead>Level</TableHead>
                <TableHead class="text-right">Covered / live</TableHead>
                <TableHead class="text-right">Coverage</TableHead>
                <TableHead class="w-1/4 max-sm:hidden">
                  <span class="sr-only">Bar</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow
                v-for="i in data.coverage.indexes"
                :key="i.indexName"
                data-testid="coverage-index-row"
                :data-index="i.indexName"
                :data-level="i.level"
              >
                <TableCell class="whitespace-normal">
                  <code
                    class="break-all whitespace-normal font-mono text-[13px]"
                    :title="i.indexName"
                    >{{ i.indexName }}</code
                  >
                </TableCell>
                <TableCell class="font-mono text-xs text-muted-foreground">{{
                  OBSERVER_LEVEL_LABEL[i.level]
                }}</TableCell>
                <TableCell class="text-right tabular-nums">
                  <template v-if="i.coverage.value"
                    >{{ i.coverage.value.numerator }} /
                    {{ i.coverage.value.denominator }}</template
                  >
                  <span v-else class="text-muted-foreground"
                    >{{ i.liveChunks }} live</span
                  >
                </TableCell>
                <TableCell class="text-right">
                  <strong v-if="i.coverage.value" class="tabular-nums">{{
                    formatRatio(i.coverage.value.ratio)
                  }}</strong>
                  <StatusChip v-else kind="na" />
                </TableCell>
                <TableCell class="max-sm:hidden">
                  <div
                    v-if="i.coverage.value"
                    class="h-1.5 overflow-hidden rounded-full bg-muted"
                    aria-hidden="true"
                  >
                    <div
                      class="h-full rounded-full bg-primary"
                      :style="{ width: `${i.coverage.value.ratio * 100}%` }"
                    />
                  </div>
                </TableCell>
              </TableRow>
            </TableBody>
          </Table>
        </template>
      </DataFigure>

      <KpiStrip
        v-if="missing.length > 0"
        :cols="missing.length === 1 ? 1 : 2"
        data-testid="figures-not-measured"
      >
        <KpiTile
          v-for="m in missing"
          :key="m.key"
          :title="m.label"
          :unavailable="{ reason: m.figure.reason }"
          show-reason
          :unlocked-by="m.figure.unlockedBy"
          :docs-path="m.figure.docsPath"
          :testid="`figure-${m.key}`"
        >
          <template #info>
            <p class="text-muted-foreground">{{ m.definition }}</p>
          </template>
        </KpiTile>
      </KpiStrip>
      <div
        v-if="!stabilityMissing || !lagMissing"
        class="grid border-b border-border"
        :class="!stabilityMissing && !lagMissing && 'lg:grid-cols-2'"
      >
        <template v-if="!stabilityMissing">
          <DataFigure
            panel
            :class="
              lagMissing
                ? ''
                : 'border-b border-border lg:border-r lg:border-b-0'
            "
            label="ID stability"
            :status="data.idStability.status"
            :reason="data.idStability.reason"
            :unlocked-by="data.idStability.unlockedBy"
            :docs-path="data.idStability.docsPath"
            definition="Of the chunks of a source version re-ingested unchanged, how many kept their chunk_id."
            testid="figure-stability"
          >
            <ul
              v-if="data.idStability.value"
              class="flex flex-col gap-2.5"
              data-testid="stability-rows"
            >
              <li
                v-for="r in data.idStability.value"
                :key="r.idMode"
                class="flex items-center gap-2 text-sm"
                data-testid="stability-row"
                :data-id-mode="r.idMode"
                :data-status="r.stability.status"
              >
                <code class="w-28 shrink-0 font-mono text-[13px]">{{
                  r.idMode
                }}</code>
                <div
                  v-if="r.stability.value"
                  class="h-1.5 flex-1 overflow-hidden rounded-full bg-muted"
                  aria-hidden="true"
                >
                  <div
                    class="h-full rounded-full"
                    :class="
                      r.stability.status === 'partial'
                        ? 'bg-warning'
                        : 'bg-primary'
                    "
                    :style="{ width: `${r.stability.value.ratio * 100}%` }"
                  />
                </div>
                <span v-else class="flex-1" />
                <strong v-if="r.stability.value" class="text-lg tabular-nums">{{
                  formatRatio(r.stability.value.ratio)
                }}</strong>
                <StatusChip
                  v-if="r.stability.status === 'partial'"
                  kind="partial"
                  data-testid="stability-partial"
                />
                <StatusChip
                  v-else-if="r.stability.status === 'unavailable'"
                  kind="na"
                  data-testid="stability-na"
                />
                <InfoPopover
                  v-if="r.stability.status !== 'available'"
                  :label="`${r.idMode} stability`"
                  :text="r.stability.reason"
                  :unlocked-by="r.stability.unlockedBy"
                  :docs-path="r.stability.docsPath"
                />
              </li>
            </ul>
          </DataFigure>
        </template>
        <template v-if="!lagMissing">
          <DataFigure
            panel
            label="Lag"
            unavailable-text="not measured"
            :status="data.lag.status"
            :reason="data.lag.reason"
            :unlocked-by="data.lag.unlockedBy"
            :docs-path="data.lag.docsPath"
            definition="Time from a source change to the first index event that carries its source_hash. Resync baselines do not count."
            testid="figure-lag"
          >
            <template v-if="data.lag.value">
              <p
                v-if="data.lag.value.medianSeconds === null"
                class="text-xs text-muted-foreground"
                data-testid="lag-none"
              >
                No source change reached the index in this range: the lag is
                measured from a source change to its index write.
              </p>
              <dl
                class="grid grid-cols-3 gap-x-4 gap-y-3 sm:grid-cols-5"
                :class="stabilityMissing ? '' : 'lg:grid-cols-3 xl:grid-cols-5'"
                data-testid="lag-table"
              >
                <div>
                  <dd
                    class="text-2xl font-semibold tabular-nums"
                    data-testid="lag-median"
                  >
                    {{ lagText(data.lag.value.medianSeconds) }}
                  </dd>
                  <dt class="text-xs text-muted-foreground">median</dt>
                </div>
                <div>
                  <dd
                    class="text-2xl font-semibold tabular-nums"
                    data-testid="lag-p95"
                  >
                    {{ lagText(data.lag.value.p95Seconds) }}
                  </dd>
                  <dt class="text-xs text-muted-foreground">p95</dt>
                </div>
                <div>
                  <dd
                    class="text-2xl font-semibold tabular-nums"
                    data-testid="lag-max"
                  >
                    {{ lagText(data.lag.value.maxS) }}
                  </dd>
                  <dt class="text-xs text-muted-foreground">max</dt>
                </div>
                <div>
                  <dd
                    :class="[
                      'text-2xl font-semibold tabular-nums',
                      data.lag.value.pending.count > 0 ? 'text-warning' : '',
                    ]"
                    data-testid="lag-pending"
                  >
                    {{ data.lag.value.pending.count }}
                  </dd>
                  <dt class="text-xs text-muted-foreground">
                    pending<template
                      v-if="data.lag.value.pending.oldestAgeS !== null"
                      >,
                      <span data-testid="lag-oldest-pending">{{
                        formatSeconds(data.lag.value.pending.oldestAgeS)
                      }}</span>
                      oldest</template
                    >
                  </dt>
                </div>
                <div>
                  <dd
                    class="text-2xl font-semibold text-muted-foreground tabular-nums"
                    data-testid="lag-measured"
                  >
                    {{ data.lag.value.measured }}
                  </dd>
                  <dt
                    class="flex items-center gap-1 text-xs text-muted-foreground"
                  >
                    measured
                    <InfoPopover
                      label="lag uncertainty"
                      :text="`Each lag can be off by up to ±${formatSeconds(data.lag.value.uncertaintyS)} (the timing uncertainty of the two events). Pending changes are not in the median.`"
                      testid="lag-uncertainty"
                    />
                  </dt>
                </div>
              </dl>
            </template>
          </DataFigure>
        </template>
      </div>
    </template>
  </div>
</template>
