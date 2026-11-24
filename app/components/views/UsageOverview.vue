<script setup lang="ts">
/** Usage overview: M3, M4, M5 and M8 with their fractions, the M8 support figures, C6 with its coverage, and omissions by kind. */
import type { EnvironmentMetrics, MetricId } from "#shared/metrics";
import { OMISSION_CATALOG, type OmissionSummary } from "#shared/omissions";
import C6Card from "@/components/views/C6Card.vue";
import RatioStat from "@/components/views/RatioStat.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import { Badge } from "@/components/ui/badge";

const props = defineProps<{
  metrics: EnvironmentMetrics;
  omissions: OmissionSummary;
}>();

const HEADLINE: MetricId[] = ["M3", "M4", "M5", "M8"];
const SUPPORT: MetricId[] = ["M8_SCORED", "M8_COMPLETE"];

const byId = computed(
  () => new Map(props.metrics.metrics.map((m) => [m.id, m])),
);
const headline = computed(() =>
  HEADLINE.flatMap((id) => byId.value.get(id) ?? []),
);
const support = computed(() =>
  SUPPORT.flatMap((id) => byId.value.get(id) ?? []),
);
const c6 = computed(() => byId.value.get("C6") ?? null);
const peak = computed(() =>
  Math.max(1, ...props.omissions.kinds.map((k) => k.count ?? 0)),
);
</script>

<template>
  <div class="flex flex-col gap-8">
    <section>
      <div
        class="grid gap-4 md:grid-cols-2 xl:grid-cols-4"
        data-testid="usage-metrics"
      >
        <RatioStat v-for="m in headline" :key="m.id" :metric="m" />
      </div>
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

    <section data-testid="usage-m8-support">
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
          v-for="k in omissions.kinds"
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
    </section>
  </div>
</template>
