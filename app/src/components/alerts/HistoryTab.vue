<script setup lang="ts">
/** The episodes of the rules, the open ones first, then the newest, page by page. */
import AlertsTableHeader from "@/components/alerts/AlertsTableHeader.vue";
import { keepPreviousData, useQuery } from "@tanstack/vue-query";
import { computed, watch } from "vue";
import EpisodeDeliveries from "@/components/alerts/EpisodeDeliveries.vue";
import QueryState from "@/components/app/QueryState.vue";
import RowsSkeleton from "@/components/app/RowsSkeleton.vue";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import PaginationBar from "@/components/views/PaginationBar.vue";
import { useKeysetPager } from "@/composables/useKeysetPager";
import { listAlertEpisodesOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type {
  AlertsChannelBody as Channel,
  AlertsEpisodeBody as Episode,
  AlertsMetricBody as Metric,
  AlertsRuleBody as Rule,
} from "@/generated/api/types.gen";
import { formatAlertAgo, formatValue } from "@/lib/alerts";
import { formatSeconds } from "@/lib/format";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";

const props = defineProps<{
  projectId: string;
  environmentId: string | undefined;
  /** Only the episodes of this rule; empty for all. */
  ruleId: string;
  rules: Rule[];
  metrics: Metric[];
  channels: Channel[];
  environmentName: ((id: string) => string) | null;
  now: number | null;
}>();
const emit = defineEmits<{ open: [ruleId: string] }>();

const pager = useKeysetPager();
watch(
  () => [props.environmentId, props.ruleId],
  () => pager.reset(),
);

const query = useQuery(
  computed(() => ({
    ...listAlertEpisodesOptions({
      path: { projectId: props.projectId },
      query: {
        ...(props.environmentId === undefined
          ? {}
          : { environmentId: props.environmentId }),
        ...(props.ruleId === "" ? {} : { ruleId: props.ruleId }),
        ...(pager.cursor.value === undefined
          ? {}
          : { cursor: pager.cursor.value }),
      },
    }),
    placeholderData: keepPreviousData,
    refetchInterval: 30_000,
  })),
);
const items = computed(() => query.data.value?.items ?? []);
const next = computed(() => query.data.value?.nextCursor ?? null);

const ruleOf = (e: Episode): Rule | undefined =>
  props.rules.find((r) => r.id === e.ruleId);

function values(e: Episode): [string, string, string] {
  const unit = props.metrics.find((m) => m.id === e.ruleMetric)?.unit ?? "";
  const kind = { unit, stat: e.ruleStat };
  return [
    formatValue(e.firstValue, kind),
    formatValue(e.worstValue, kind),
    formatValue(e.lastValue, kind),
  ];
}

/** Why an episode closed without resolving. */
const CLOSED_BY = {
  edited: "rule edited",
  disabled: "rule disabled",
  deleted: "rule deleted",
} as const;

function stateOf(e: Episode) {
  if (e.endReason === null)
    return e.silenced
      ? { id: "silenced", word: "open", sub: "silenced" }
      : { id: "open", word: "open", sub: "" };
  if (e.endReason === "resolved")
    return { id: "resolved", word: "resolved", sub: "" };
  return { id: e.endReason, word: "closed", sub: CLOSED_BY[e.endReason] };
}

function duration(e: Episode, now: number): string {
  const end = e.endedAt === null ? now : Date.parse(e.endedAt);
  return formatSeconds((end - Date.parse(e.startedAt)) / 1000);
}
</script>

<template>
  <div>
    <p class="border-b border-border px-3.5 py-2 text-sm text-muted-foreground">
      An episode starts when a rule crosses its threshold and ends after two
      clean checks in a row. Open episodes come first.
    </p>
    <QueryState
      :pending="query.isPending.value"
      :error="query.error.value"
      @retry="query.refetch()"
    >
      <template #loading>
        <RowsSkeleton :rows="3" height="h-12" />
      </template>
      <p
        v-if="items.length === 0"
        class="border-b border-border px-3.5 py-6 text-sm text-muted-foreground"
        data-testid="alert-episodes-empty"
      >
        No episode yet. A rule that crosses its threshold appears here.
      </p>
      <template v-else>
        <Table :class="['md:min-w-[760px]', CARD_TABLE]">
          <AlertsTableHeader
            :columns="[
              'State',
              'Rule',
              environmentName ? 'Environment' : '',
              'Started',
              'Duration',
              'First, worst, last',
              'Deliveries',
            ]"
          />
          <TableBody :class="CARD_BODY">
            <TableRow
              v-for="e in items"
              :key="e.id"
              :class="CARD_ROW"
              :data-testid="`alert-episode-row-${e.id}`"
            >
              <TableCell :class="['px-3.5 py-2.5', CARD_CELL]">
                <div
                  class="flex flex-col"
                  data-testid="alert-episode-state"
                  :data-state="stateOf(e).id"
                >
                  <span
                    :class="[
                      'font-mono text-xs',
                      stateOf(e).id === 'open' && 'text-destructive',
                    ]"
                    >{{ stateOf(e).word }}</span
                  >
                  <span
                    v-if="stateOf(e).sub"
                    class="text-xs text-muted-foreground"
                    >{{ stateOf(e).sub }}</span
                  >
                </div>
              </TableCell>
              <TableCell :class="['py-2.5', CARD_CELL]">
                <span v-if="e.ruleDeleted" class="font-medium"
                  >{{ e.ruleName }} (deleted)</span
                >
                <button
                  v-else
                  type="button"
                  class="rounded-sm text-left font-medium outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
                  @click="emit('open', e.ruleId)"
                >
                  {{ e.ruleName }}
                </button>
                <span
                  v-if="ruleOf(e)"
                  :class="[
                    'ml-1.5 font-mono text-[11px]',
                    ruleOf(e)?.severity === 'critical'
                      ? 'text-destructive'
                      : 'text-warning',
                  ]"
                  >{{ ruleOf(e)?.severity }}</span
                >
              </TableCell>
              <TableCell
                v-if="environmentName"
                :class="['py-2.5', CARD_CELL, 'max-md:col-span-2']"
                >{{ environmentName(e.environmentId) }}</TableCell
              >
              <TableCell
                :class="['py-2.5', CARD_CELL, CARD_LABELLED]"
                data-label="Started"
              >
                <time :datetime="e.startedAt" :title="e.startedAt">{{
                  now === null ? "" : formatAlertAgo(e.startedAt, now)
                }}</time>
              </TableCell>
              <TableCell
                :class="['py-2.5 font-mono', CARD_CELL, CARD_LABELLED]"
                data-label="Duration"
                >{{ now === null ? "" : duration(e, now) }}</TableCell
              >
              <TableCell
                :class="[
                  'py-2.5 font-mono text-[13px]',
                  CARD_CELL,
                  'max-md:col-span-2',
                ]"
                >{{ values(e)[0] }},
                <span class="font-semibold">{{ values(e)[1] }}</span>,
                {{ values(e)[2] }}</TableCell
              >
              <TableCell
                :class="['py-2.5 pr-3.5', CARD_CELL, 'max-md:col-span-2']"
              >
                <EpisodeDeliveries :episode="e" :channels="channels" />
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
        <PaginationBar
          class="px-3.5 pb-3"
          :shown="items.length"
          :has-newer="pager.hasNewer.value"
          :has-older="next !== null"
          :noun="items.length === 1 ? 'episode' : 'episodes'"
          order="open first, then newest"
          :busy="query.isPlaceholderData.value"
          @newer="pager.newer()"
          @older="next !== null && pager.older(next)"
        />
      </template>
    </QueryState>
  </div>
</template>
