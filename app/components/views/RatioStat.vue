<script setup lang="ts">
/**
 * One metric as numerator, denominator and ratio. An unavailable metric shows its reason and
 * no figure: a ratio is never invented from a missing signal.
 */
import type { MetricResult } from "#shared/metrics";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import { formatRatio } from "@/lib/format";

defineProps<{ metric: MetricResult }>();
</script>

<template>
  <article
    class="flex flex-col rounded-lg border bg-card p-4"
    :class="
      metric.status === 'available'
        ? 'border-border'
        : 'border-dashed border-warning/50'
    "
    :data-testid="`metric-${metric.id}`"
    :data-status="metric.status"
  >
    <h3 class="text-sm leading-snug font-medium">
      {{ metric.label }}
      <span
        class="ml-1 font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
        title="Metric code, as used in the docs and the API"
        data-testid="metric-code"
        >{{ metric.id }}</span
      >
    </h3>

    <template
      v-if="
        metric.status === 'available' &&
        metric.numerator !== null &&
        metric.denominator !== null
      "
    >
      <p class="mt-4 flex items-baseline gap-2">
        <span
          class="text-3xl font-semibold tabular-nums"
          data-testid="metric-ratio"
        >
          {{ formatRatio(metric.ratio) ?? "no ratio" }}
        </span>
      </p>
      <p
        class="mt-1 text-sm text-muted-foreground tabular-nums"
        data-testid="metric-fraction"
      >
        <strong class="text-foreground">{{ metric.numerator }}</strong> of
        <strong class="text-foreground">{{ metric.denominator }}</strong>
        {{ metric.unit }}
      </p>
      <div
        class="mt-3 h-1.5 overflow-hidden rounded-full bg-muted"
        aria-hidden="true"
      >
        <div
          class="h-full rounded-full bg-primary"
          :style="{ width: `${(metric.ratio ?? 0) * 100}%` }"
        />
      </div>
      <p v-if="metric.reason" class="mt-2 text-xs text-muted-foreground">
        <DocLinkedText :text="metric.reason" />
      </p>
    </template>
    <div v-else class="mt-4">
      <UnavailableBanner
        compact
        what="This metric"
        :reason="metric.reason"
        :testid="`metric-${metric.id}-unavailable`"
      />
    </div>

    <p class="mt-4 text-xs leading-relaxed text-muted-foreground">
      {{ metric.definition }}
    </p>
  </article>
</template>
