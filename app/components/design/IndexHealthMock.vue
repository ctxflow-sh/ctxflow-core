<script setup lang="ts">
/** Mockup of the Index view: renders one `IndexHealth` response. */
import { Database } from "@lucide/vue";
import DataFigure from "@/components/design/DataFigure.vue";
import { Badge } from "@/components/ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime, formatRatio, formatSeconds } from "@/lib/format";
import { viewStateOf, type IndexHealth } from "@/design/index-health";

const props = defineProps<{ data: IndexHealth }>();
const state = computed(() => viewStateOf(props.data));
</script>

<template>
  <div class="flex flex-col gap-4" data-testid="index-health">
    <div
      class="flex flex-wrap items-center gap-2 text-xs text-muted-foreground"
      data-testid="range-badge"
    >
      <Badge variant="outline">{{ data.range.label }}</Badge>
      <span
        >"Now" figures computed at
        <span class="font-mono">{{ formatDateTime(data.asOf) }} UTC</span></span
      >
    </div>

    <div
      v-if="state === 'empty'"
      class="rounded-lg border border-dashed border-border bg-muted/20 p-8 text-center"
      data-testid="index-empty"
    >
      <Database class="mx-auto mb-3 size-6 text-muted-foreground" />
      <p class="text-sm font-medium">No index events in this range</p>
      <p class="mx-auto mt-1 max-w-md text-sm text-muted-foreground">
        The index observer is connected, but it reported nothing between the two
        dates. Observers send events only on changes: widen the range.
      </p>
    </div>

    <template v-else>
      <div class="grid gap-4 lg:grid-cols-2">
        <DataFigure
          label="Source coverage of live chunks"
          code="C1 · M1"
          :status="data.coverage.total.status"
          :reason="data.coverage.total.reason"
          :unlocked-by="data.coverage.total.unlockedBy"
          :docs-path="data.coverage.total.docsPath"
          definition="Live chunks that declare source_id and source_version, over live chunks, at the end of the range."
          testid="figure-coverage"
        >
          <template v-if="data.coverage.total.value">
            <p class="flex items-baseline gap-2">
              <span
                class="text-3xl font-semibold tabular-nums"
                data-testid="coverage-total-ratio"
                >{{ formatRatio(data.coverage.total.value.ratio) }}</span
              >
              <span class="text-sm text-muted-foreground tabular-nums"
                ><strong class="text-foreground">{{
                  data.coverage.total.value.numerator
                }}</strong>
                of
                <strong class="text-foreground">{{
                  data.coverage.total.value.denominator
                }}</strong>
                chunks · all indexes</span
              >
            </p>
            <ul
              class="mt-4 flex flex-col gap-3"
              data-testid="coverage-by-index"
            >
              <li
                v-for="i in data.coverage.indexes"
                :key="i.indexName"
                data-testid="coverage-index-row"
                :data-index="i.indexName"
              >
                <div class="flex items-baseline justify-between gap-2 text-sm">
                  <span class="flex items-center gap-2">
                    <code class="font-mono text-[13px]">{{ i.indexName }}</code>
                    <Badge variant="outline" class="font-mono">{{
                      i.level
                    }}</Badge>
                  </span>
                  <span
                    v-if="i.coverage.value"
                    class="text-muted-foreground tabular-nums"
                    ><strong class="text-foreground">{{
                      formatRatio(i.coverage.value.ratio)
                    }}</strong>
                    · {{ i.coverage.value.numerator }} of
                    {{ i.coverage.value.denominator }}</span
                  >
                  <span v-else class="font-mono text-xs text-muted-foreground"
                    >n/a</span
                  >
                </div>
                <div
                  v-if="i.coverage.value"
                  class="mt-1 h-1.5 overflow-hidden rounded-full bg-muted"
                  aria-hidden="true"
                >
                  <div
                    class="h-full rounded-full bg-primary"
                    :style="{ width: `${i.coverage.value.ratio * 100}%` }"
                  />
                </div>
              </li>
            </ul>
          </template>
        </DataFigure>

        <DataFigure
          label="ID stability by id_mode"
          code="M2"
          :status="data.idStability.status"
          :reason="data.idStability.reason"
          :unlocked-by="data.idStability.unlockedBy"
          :docs-path="data.idStability.docsPath"
          definition="Of the chunks of a source version that was re-ingested unchanged, how many kept their chunk_id."
          testid="figure-stability"
        >
          <ul
            v-if="data.idStability.value"
            class="flex flex-col gap-4"
            data-testid="stability-rows"
          >
            <li
              v-for="r in data.idStability.value"
              :key="r.idMode"
              class="flex flex-col gap-1"
              data-testid="stability-row"
              :data-id-mode="r.idMode"
              :data-status="r.stability.status"
            >
              <p class="flex items-baseline justify-between gap-2 text-sm">
                <code class="font-mono text-[13px]"
                  >id_mode = {{ r.idMode }}</code
                >
                <span
                  v-if="r.stability.value"
                  class="text-muted-foreground tabular-nums"
                  ><strong class="text-lg text-foreground">{{
                    formatRatio(r.stability.value.ratio)
                  }}</strong>
                  · {{ r.stability.value.numerator }} of
                  {{ r.stability.value.denominator }}
                  chunks</span
                >
                <span v-else class="font-mono text-xs text-muted-foreground"
                  >n/a</span
                >
              </p>
              <div
                v-if="r.stability.value"
                class="h-1.5 overflow-hidden rounded-full bg-muted"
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
              <p
                v-if="r.stability.status === 'partial'"
                class="text-xs text-warning"
                data-testid="stability-partial"
              >
                <span class="font-mono tracking-wider uppercase">partial</span>
                · {{ r.stability.reason }}
              </p>
              <p
                v-if="r.stability.status === 'unavailable'"
                class="text-xs text-muted-foreground"
                data-testid="stability-na"
              >
                {{ r.stability.reason }}
              </p>
            </li>
          </ul>
        </DataFigure>
      </div>

      <DataFigure
        label="Adds and deletes per day"
        code="S9"
        :status="data.daily.status"
        :reason="data.daily.reason"
        :unlocked-by="data.daily.unlockedBy"
        :docs-path="data.daily.docsPath"
        definition="Index events by UTC day. A resync is a baseline, not a change: it is counted apart."
        testid="figure-daily"
      >
        <template v-if="data.daily.value">
          <div
            class="mb-3 flex flex-wrap items-center gap-3 text-xs text-muted-foreground"
          >
            <Badge variant="soft" data-testid="daily-range">{{
              data.daily.value.range.label
            }}</Badge>
            <span class="flex items-center gap-1"
              ><span class="size-2 rounded-sm bg-primary" /> insert</span
            >
            <span class="flex items-center gap-1"
              ><span class="size-2 rounded-sm bg-brand-aqua" /> update</span
            >
            <span class="flex items-center gap-1"
              ><span class="size-2 rounded-sm bg-destructive" /> delete</span
            >
          </div>
          <div
            class="flex h-32 items-end gap-0.5 border-b border-border"
            role="img"
            aria-label="Index changes per day"
            data-testid="daily-chart"
          >
            <div
              v-for="d in data.daily.value.days"
              :key="d.day"
              class="group relative flex h-full flex-1 flex-col-reverse"
              :title="`${d.day}: ${d.inserts} inserts, ${d.updates} updates, ${d.deletes} deletes${d.baselines > 0 ? `, ${d.baselines} baseline` : ''}`"
              data-testid="daily-bar"
              :data-day="d.day"
            >
              <div
                class="bg-primary"
                :style="{
                  height: `${(d.inserts / data.daily.value.peak) * 100}%`,
                }"
              />
              <div
                class="bg-brand-aqua"
                :style="{
                  height: `${(d.updates / data.daily.value.peak) * 100}%`,
                }"
              />
              <div
                class="bg-destructive"
                :style="{
                  height: `${(d.deletes / data.daily.value.peak) * 100}%`,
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
            v-if="data.daily.value.days.some((d) => d.baselines > 0)"
            class="mt-2 text-xs text-muted-foreground"
            data-testid="daily-baselines"
          >
            Baselines (resync, not changes):
            <span
              v-for="d in data.daily.value.days.filter((x) => x.baselines > 0)"
              :key="d.day"
              class="font-mono"
              >{{ d.baselines }} chunks on {{ d.day }}</span
            >.
          </p>
        </template>
      </DataFigure>

      <DataFigure
        label="Lag, source to index"
        code="S9 + S10"
        :status="data.lag.status"
        :reason="data.lag.reason"
        :unlocked-by="data.lag.unlockedBy"
        :docs-path="data.lag.docsPath"
        definition="Time from a source change to the first index event that carries its source_hash. Resync baselines do not count. A delete counts until the last chunk of the source is deleted."
        testid="figure-lag"
      >
        <template v-if="data.lag.value">
          <Table data-testid="lag-table">
            <TableHeader>
              <TableRow>
                <TableHead class="text-right">Median</TableHead>
                <TableHead class="text-right">p95</TableHead>
                <TableHead class="text-right">Max</TableHead>
                <TableHead class="text-right">Measured</TableHead>
                <TableHead class="text-right">Pending</TableHead>
                <TableHead class="text-right">Oldest pending</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              <TableRow>
                <TableCell
                  class="text-right text-lg font-semibold tabular-nums"
                  data-testid="lag-median"
                  >{{ formatSeconds(data.lag.value.medianS) }}</TableCell
                >
                <TableCell
                  class="text-right text-lg font-semibold tabular-nums"
                  data-testid="lag-p95"
                  >{{ formatSeconds(data.lag.value.p95S) }}</TableCell
                >
                <TableCell
                  class="text-right text-lg font-semibold tabular-nums"
                  data-testid="lag-max"
                  >{{ formatSeconds(data.lag.value.maxS) }}</TableCell
                >
                <TableCell
                  class="text-right tabular-nums"
                  data-testid="lag-measured"
                  >{{ data.lag.value.measured }} changes</TableCell
                >
                <TableCell
                  class="text-right tabular-nums"
                  :class="
                    data.lag.value.pending.count > 0 ? 'text-warning' : ''
                  "
                  data-testid="lag-pending"
                  >{{ data.lag.value.pending.count }}</TableCell
                >
                <TableCell
                  class="text-right tabular-nums"
                  data-testid="lag-oldest-pending"
                  ><template v-if="data.lag.value.pending.oldestAgeS !== null"
                    >{{
                      formatSeconds(data.lag.value.pending.oldestAgeS)
                    }}
                    old</template
                  ><span v-else class="text-muted-foreground"
                    >none pending</span
                  ></TableCell
                >
              </TableRow>
            </TableBody>
          </Table>
          <p
            class="mt-3 rounded-md border border-dashed border-border bg-muted/20 px-3 py-2 text-xs text-muted-foreground"
            data-testid="lag-uncertainty"
          >
            Uncertainty, apart from the figures: each lag can be off by up to
            <strong class="text-foreground tabular-nums"
              >±{{ formatSeconds(data.lag.value.uncertaintyS) }}</strong
            >
            (the two polling windows added). Pending changes have no matching
            index event yet; they are not in the median.
          </p>
        </template>
      </DataFigure>
    </template>
  </div>
</template>
