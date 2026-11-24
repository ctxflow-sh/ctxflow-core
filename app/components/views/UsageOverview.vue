<script setup lang="ts">
/** Usage overview: M3, M4, M5 and M8 with their fractions, the M8 support figures, C6 with its coverage, and omissions by kind. */
import type { EnvironmentCapabilities } from "#shared/capabilities";
import {
  METRIC_CATALOG,
  type EnvironmentMetrics,
  type MetricId,
} from "#shared/metrics";
import { OMISSION_CATALOG, type OmissionSummary } from "#shared/omissions";
import C6Card from "@/components/views/C6Card.vue";
import RatioStat from "@/components/views/RatioStat.vue";
import MissingSignalGroups from "@/components/views/MissingSignalGroups.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import { Badge } from "@/components/ui/badge";
import StoppedSignals from "@/components/views/StoppedSignals.vue";
import UnevaluatedSignals from "@/components/views/UnevaluatedSignals.vue";
import { groupBySignal, groupedCodes, stoppedSignals } from "@/lib/signals";

const props = defineProps<{
  metrics: EnvironmentMetrics;
  omissions: OmissionSummary;
  /**
   * Signals of the environment. With it, the items that miss a signal fold into one line per
   * signal (unless the whole part is unavailable, which keeps the full banners).
   */
  caps?: EnvironmentCapabilities;
}>();

const HEADLINE: MetricId[] = ["M3", "M4", "M5", "M8"];
const SUPPORT: MetricId[] = ["M8_SCORED", "M8_COMPLETE"];

const byId = computed(
  () => new Map(props.metrics.metrics.map((m) => [m.id, m])),
);

/** Metrics and omission kinds that miss a signal, one group per signal; empty when none is available. */
const metricGroups = computed(() => {
  const { caps } = props;
  const shown = [...HEADLINE, ...SUPPORT, "C6" as const].flatMap(
    (id) => byId.value.get(id) ?? [],
  );
  if (caps === undefined || shown.every((m) => m.status === "unavailable")) {
    return [];
  }
  return groupBySignal(
    caps,
    shown
      .filter((m) => m.status === "unavailable")
      .map((m) => ({
        code: m.id,
        label: m.label,
        requires: METRIC_CATALOG[m.id].requires,
      })),
  );
});
const omissionGroups = computed(() => {
  const { caps } = props;
  if (
    caps === undefined ||
    props.omissions.kinds.every((k) => k.status === "unavailable")
  ) {
    return [];
  }
  return groupBySignal(
    caps,
    props.omissions.kinds
      .filter((k) => k.status === "unavailable")
      .map((k) => ({
        code: k.kind,
        label: k.label,
        requires: OMISSION_CATALOG[k.kind].requires,
      })),
  );
});
/** Stopped signals the shown metrics and omission kinds need: one warning, the figures stay. */
const stopped = computed(() =>
  props.caps === undefined
    ? []
    : stoppedSignals(props.caps, [
        ...new Set([
          ...[...HEADLINE, ...SUPPORT, "C6" as const].flatMap(
            (id) => METRIC_CATALOG[id].requires,
          ),
          ...props.omissions.kinds.flatMap(
            (k) => OMISSION_CATALOG[k.kind].requires,
          ),
        ]),
      ]),
);
const hiddenMetrics = computed(() => groupedCodes(metricGroups.value));
const hiddenKinds = computed(() => groupedCodes(omissionGroups.value));

const headline = computed(() =>
  HEADLINE.filter((id) => !hiddenMetrics.value.has(id)).flatMap(
    (id) => byId.value.get(id) ?? [],
  ),
);
const support = computed(() =>
  SUPPORT.filter((id) => !hiddenMetrics.value.has(id)).flatMap(
    (id) => byId.value.get(id) ?? [],
  ),
);
const c6 = computed(() =>
  hiddenMetrics.value.has("C6") ? null : (byId.value.get("C6") ?? null),
);
const kinds = computed(() =>
  props.omissions.kinds.filter((k) => !hiddenKinds.value.has(k.kind)),
);
const peak = computed(() =>
  Math.max(1, ...props.omissions.kinds.map((k) => k.count ?? 0)),
);
</script>

<template>
  <div class="flex flex-col gap-8">
    <StoppedSignals :signals="stopped" />
    <UnevaluatedSignals :caps="caps" />
    <section>
      <div
        class="grid gap-4 md:grid-cols-2 xl:grid-cols-4"
        data-testid="usage-metrics"
      >
        <RatioStat v-for="m in headline" :key="m.id" :metric="m" />
      </div>
      <MissingSignalGroups
        class="mt-3"
        :groups="metricGroups"
        noun="metrics"
        part="metrics"
        testid="group-usage-metrics"
      />
    </section>

    <section v-if="c6" data-testid="usage-c6">
      <h2 class="mb-1 text-sm font-medium">
        Was the retrieved context current?
      </h2>
      <p class="mb-3 text-sm text-muted-foreground">
        C6 compares each retrieved chunk with the version its source had
        published at that moment.
      </p>
      <div class="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
        <C6Card :metric="c6" />
      </div>
    </section>

    <section
      v-if="support.length > 0 || !hiddenMetrics.has('M8')"
      data-testid="usage-m8-support"
    >
      <h2 class="mb-1 text-sm font-medium">
        How far to trust "retrieved context with overlap detected" (M8)
      </h2>
      <p class="mb-3 text-sm text-muted-foreground">
        M8 counts only turns whose usage assessment is complete, and only scored
        items linked to a retrieved chunk.
      </p>
      <div class="grid gap-4 md:grid-cols-3">
        <RatioStat v-for="m in support" :key="m.id" :metric="m" />
        <div
          v-if="!hiddenMetrics.has('M8')"
          class="rounded-lg border border-border bg-card p-4"
          data-testid="usage-unlinked"
        >
          <h3 class="text-sm leading-snug font-medium">
            Scored assessments with no retrieved chunk
            <span
              class="ml-1 font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
              >left out of M8</span
            >
          </h3>
          <template v-if="metrics.unlinkedAssessments">
            <p class="mt-4 text-sm text-muted-foreground tabular-nums">
              <strong class="text-xl text-foreground">{{
                metrics.unlinkedAssessments.numerator
              }}</strong>
              of {{ metrics.unlinkedAssessments.denominator }} scored
              assessments
            </p>
          </template>
          <div v-else class="mt-4">
            <UnavailableBanner
              compact
              what="This count"
              :reason="byId.get('M8')?.reason ?? null"
              testid="usage-unlinked-unavailable"
            />
          </div>
        </div>
      </div>
    </section>

    <section data-testid="usage-omissions">
      <h2 class="mb-3 text-sm font-medium">Omissions by kind</h2>
      <ul
        class="flex flex-col divide-y divide-border rounded-lg border border-border bg-card"
      >
        <li
          v-for="k in kinds"
          :key="k.kind"
          class="grid gap-x-6 gap-y-1 p-4 md:grid-cols-[minmax(0,1fr)_16rem]"
          data-testid="omission-kind"
          :data-kind="k.kind"
          :data-status="k.status"
        >
          <div>
            <div class="flex items-center gap-2 text-sm font-medium">
              {{ k.label }}
              <Badge
                v-if="k.status === 'available'"
                :variant="k.kind === 'tool_failed' ? 'destructive' : 'soft'"
                data-testid="omission-count"
                >{{ k.count }}</Badge
              >
            </div>
            <p
              class="mt-1 max-w-2xl text-xs leading-relaxed text-muted-foreground"
            >
              {{ OMISSION_CATALOG[k.kind].definition }}
            </p>
          </div>
          <div class="self-center">
            <div
              v-if="k.status === 'available'"
              class="h-1.5 overflow-hidden rounded-full bg-muted"
              aria-hidden="true"
            >
              <div
                class="h-full rounded-full bg-primary"
                :style="{ width: `${((k.count ?? 0) / peak) * 100}%` }"
              />
            </div>
            <UnavailableBanner
              v-else
              compact
              what="This kind"
              :reason="k.reason"
              testid="omission-kind-unavailable"
            />
          </div>
        </li>
      </ul>
      <MissingSignalGroups
        class="mt-3"
        :groups="omissionGroups"
        noun="omission kinds"
        part="omissions"
        testid="group-usage-omissions"
      />
    </section>
  </div>
</template>
