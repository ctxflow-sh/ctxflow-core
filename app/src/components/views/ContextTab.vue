<script setup lang="ts">
/**
 * The Context tab: the Health tiles and four more figures of the context, then a chart per day of each share. Each
 * block fills with its own read; the charts do not wait for Health.
 */
import { computed } from "vue";
import { RouterLink } from "vue-router";
import ContextTiles from "@/components/views/ContextTiles.vue";
import HealthTiles from "@/components/views/HealthTiles.vue";
import RatioChart from "@/components/views/RatioChart.vue";
import {
  useDrillDownLinks,
  type DrillDown,
} from "@/composables/useDrillDownLinks";
import type {
  AnalyticsContextMetricsBody as ContextMetrics,
  AnalyticsHealthBody as Health,
  AnalyticsStaleContextMetricsBody as StaleMetrics,
} from "@/generated/api/types.gen";
import { missingSignal } from "@/lib/missing-signal";
import { outsideNote, type BlockRead } from "@/lib/overview";

const props = defineProps<
  DrillDown & {
    health: BlockRead<Health>;
    stale: BlockRead<StaleMetrics>;
    context: BlockRead<ContextMetrics>;
    requestedDays: string[];
  }
>();

const HEIGHT = 140;

const { conversations, view } = useDrillDownLinks(props);
const quality = computed(() => view("usage"));

/** The short "why" of a Health figure, once Health is here: the same as its tile says. */
const whyOf = (figure: string) =>
  props.health.data ? missingSignal(props.health.data, figure) : null;

const charts = computed(() => {
  const data = props.context.data;
  const figureOf = (
    key: "missingRetrieval" | "failedTools" | "failedRetrievals",
  ) => data && { window: data.window, figure: data[key] };
  return [
    {
      testid: "missing-retrieval",
      title: "Missing retrieval",
      unit: "turns",
      data: figureOf("missingRetrieval"),
      why: whyOf("missing-retrieval"),
      to: conversations("missing-retrieval"),
    },
    {
      testid: "failed-tools",
      title: "Failed tools",
      unit: "calls",
      data: figureOf("failedTools"),
      why: whyOf("failed-tools"),
      to: conversations("failed-tool"),
    },
    {
      testid: "failed-retrievals",
      title: "Failed retrieval calls",
      unit: "calls",
      data: figureOf("failedRetrievals"),
      why: null,
      to: conversations("failed-retrieval"),
    },
  ];
});

const outside = computed(() => {
  const data = props.context.data;
  return outsideNote(
    [props.stale.data?.stale.startedOutside ?? 0, "item"],
    [data?.missingRetrieval.startedOutside ?? 0, "turn"],
    [data?.failedTools.startedOutside ?? 0, "tool call"],
    [data?.failedRetrievals.startedOutside ?? 0, "retrieval call"],
  );
});
</script>

<template>
  <div class="flex flex-col">
    <h2 class="sr-only">Context figures</h2>
    <HealthTiles :health="health" :range="range" :path-of="pathOf" />
    <ContextTiles :health="health" :range="range" :path-of="pathOf" />
    <div class="grid grid-cols-1 lg:grid-cols-2">
      <RatioChart
        title="Stale context"
        testid="stale-context"
        what="the stale context"
        unit="items"
        :data="
          stale.data && { window: stale.data.window, figure: stale.data.stale }
        "
        :failed="stale.failed"
        :requested-days="requestedDays"
        :height="HEIGHT"
        :to="conversations('stale')"
        class="border-b border-border lg:border-r"
        @retry="stale.retry()"
      />
      <RatioChart
        v-for="(c, i) in charts"
        :key="c.testid"
        v-bind="c"
        what="the context figures"
        :failed="context.failed"
        :quiet="i > 0"
        :requested-days="requestedDays"
        :height="HEIGHT"
        class="border-b border-border lg:odd:border-r"
        @retry="context.retry()"
      />
    </div>
    <!-- Room for two lines under `xl`: what the answers add must not move what follows. -->
    <p
      class="min-h-[45px] border-b border-border px-3.5 py-1.5 text-xs text-muted-foreground xl:min-h-0"
      data-testid="chart-days-note"
    >
      Days are in UTC.
      <span v-if="outside" data-testid="started-outside">{{ outside }}.</span>
    </p>
    <p class="px-3.5 py-2.5 text-[13px] text-muted-foreground">
      Documents delivered most, selection steps and trace quality ·
      <RouterLink
        :to="quality"
        class="text-primary underline-offset-2 hover:underline"
        data-testid="context-quality-link"
        >Open Context quality →</RouterLink
      >
    </p>
  </div>
</template>
