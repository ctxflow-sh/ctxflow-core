<script setup lang="ts">
/** Index view: renders one `IndexHealth` response (health of the index the agents retrieve from). */

import { computed } from "vue";
import { Database, RefreshCw } from "@lucide/vue";
import { appliedRangeText } from "@/lib/range";
import DataFigure from "@/components/views/DataFigure.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import StatusChip from "@/components/views/StatusChip.vue";
import { Badge } from "@/components/ui/badge";
import { formatDateTime, formatRatio, formatSeconds } from "@/lib/format";
import type { IndexHealth } from "#shared/data-views";
import { viewStateOf } from "@/lib/data-views";

const props = defineProps<{ data: IndexHealth }>();
/** A lag in words; "not measured" while no change was measured (never a 0). */
const lagText = (seconds: number | null): string =>
  seconds === null ? "not measured" : formatSeconds(seconds);
const state = computed(() => viewStateOf(props.data));

const baselineDays = computed(
  () => props.data.daily.value?.days.filter((d) => d.baselines > 0) ?? [],
);
</script>

<template>
  <div
    class="flex flex-col lg:min-h-0 lg:flex-1 lg:overflow-auto"
    data-testid="index-health"
  >
    <div
      class="flex flex-wrap items-center gap-2 border-b border-border px-4 py-1.5 text-xs text-muted-foreground"
      data-testid="range-badge"
    >
      <Badge variant="outline">{{ appliedRangeText(data.range) }}</Badge>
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
      <div class="grid border-b border-border lg:grid-cols-2">
        <DataFigure
          panel
          class="border-b border-border lg:border-r lg:border-b-0"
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
                i.level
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
            <ul
              class="mt-3 flex flex-col gap-2"
              data-testid="coverage-by-index"
            >
              <li
                v-for="i in data.coverage.indexes"
                :key="i.indexName"
                class="flex items-center gap-2 text-sm"
                data-testid="coverage-index-row"
                :data-index="i.indexName"
                :data-level="i.level"
              >
                <code
                  class="min-w-20 max-w-[45%] shrink-0 break-all font-mono text-[13px]"
                  :title="i.indexName"
                  >{{ i.indexName }}</code
                >
                <div
                  v-if="i.coverage.value"
                  class="h-1.5 flex-1 overflow-hidden rounded-full bg-muted"
                  aria-hidden="true"
                >
                  <div
                    class="h-full rounded-full bg-primary"
                    :style="{ width: `${i.coverage.value.ratio * 100}%` }"
                  />
                </div>
                <span v-else class="flex-1" />
                <strong v-if="i.coverage.value" class="tabular-nums">{{
                  formatRatio(i.coverage.value.ratio)
                }}</strong>
                <StatusChip v-else kind="na" />
              </li>
            </ul>
          </template>
        </DataFigure>

        <DataFigure
          panel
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
      </div>

      <div class="grid lg:min-h-0 lg:flex-1 lg:grid-cols-4">
        <DataFigure
          panel
          class="border-b border-border lg:col-span-3 lg:border-r lg:border-b-0"
          label="Changes per UTC day"
          :status="data.daily.status"
          :reason="data.daily.reason"
          :unlocked-by="data.daily.unlockedBy"
          :docs-path="data.daily.docsPath"
          definition="Index events by UTC day (not your local day; the range shown is in your time zone): adds, updates and deletes together. A resync is a baseline, not a change, and is counted apart."
          testid="figure-daily"
        >
          <template v-if="data.daily.value">
            <div class="flex items-baseline gap-2">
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
            </div>
            <div
              class="mt-3 flex h-24 items-end gap-0.5 border-b border-border lg:h-auto lg:max-h-72 lg:min-h-40 lg:flex-1"
              role="img"
              aria-label="Index changes per UTC day"
              data-testid="daily-chart"
            >
              <div
                v-for="d in data.daily.value.days"
                :key="d.day"
                class="flex h-full flex-1 items-end"
                :title="`${d.day}: ${d.total}`"
                data-testid="daily-bar"
                :data-day="d.day"
              >
                <div
                  class="w-full bg-primary"
                  :style="{
                    height: `${data.daily.value.peak > 0 ? (d.total / data.daily.value.peak) * 100 : 0}%`,
                  }"
                />
              </div>
            </div>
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
              <RefreshCw class="size-3.5" aria-hidden="true" />
              <span class="font-mono">{{
                baselineDays.map((d) => `${d.baselines} on ${d.day}`).join(", ")
              }}</span>
            </p>
          </template>
        </DataFigure>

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
              v-if="data.lag.value.medianS === null"
              class="text-xs text-muted-foreground"
              data-testid="lag-none"
            >
              No source change reached the index in this range: the lag is
              measured from a source change to its index write.
            </p>
            <dl
              class="grid grid-cols-3 gap-x-4 gap-y-3 sm:grid-cols-5 lg:grid-cols-2"
              data-testid="lag-table"
            >
              <div>
                <dd
                  class="text-2xl font-semibold tabular-nums"
                  data-testid="lag-median"
                >
                  {{ lagText(data.lag.value.medianS) }}
                </dd>
                <dt class="text-xs text-muted-foreground">median</dt>
              </div>
              <div>
                <dd
                  class="text-2xl font-semibold tabular-nums"
                  data-testid="lag-p95"
                >
                  {{ lagText(data.lag.value.p95S) }}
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
      </div>
    </template>
  </div>
</template>
