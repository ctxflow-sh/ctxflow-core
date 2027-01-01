<script setup lang="ts">
/** The value now and whether the rule would fire, or why it is not judged. Its first line is the only live region. */
import { computed } from "vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import type { ConditionPreview } from "@/composables/useConditionPreview";
import type { AlertsMetricBody as Metric } from "@/generated/api/types.gen";
import { formatValue, sampleNoun, windowOf } from "@/lib/alerts";
import { formatCount } from "@/lib/format";

const props = defineProps<{
  preview: ConditionPreview;
  metric: Metric;
  stat: string;
  minSamples: number;
  windowSeconds: number;
  environment: string;
}>();

const data = computed(() => props.preview.data.value);
const failed = computed(() => props.preview.failed.value);
const loading = computed(() => props.preview.loading.value);
const pending = computed(() => props.preview.pending.value);
const noun = computed(() => sampleNoun(props.metric));
const window = computed(() => windowOf(props.windowSeconds).long);

const view = computed(() => {
  const d = data.value;
  if (!d) return null;
  const value =
    d.value === null
      ? null
      : formatValue(d.value, { unit: props.metric.unit, stat: props.stat });
  const fires = d.wouldFire
    ? { text: "would fire now", tone: "text-destructive", fire: "true" }
    : { text: "would not fire now", tone: "text-success", fire: "false" };
  const unknown = { tone: "text-muted-foreground", fire: "unknown" };
  switch (d.reason) {
    case "no_data":
      return {
        value: "No value",
        ...unknown,
        text: "no data",
        help: `No ${noun.value} in ${props.environment} over the last ${window.value}. The rule would read no data and show “no data” in the list.`,
      };
    case "below_min_samples":
      return {
        value: `Fewer than ${formatCount(props.minSamples)} ${sampleNoun(props.metric, props.minSamples)}`,
        ...unknown,
        text: "no data",
        help: `The rule needs at least ${formatCount(props.minSamples)} ${sampleNoun(props.metric, props.minSamples)} in the last ${window.value}. Below the minimum it reads no data. Lower “At least” or pick a longer window.`,
      };
    case "nothing_received":
      return {
        value: value ?? "No value",
        ...(d.wouldFire ? fires : unknown),
        text: "nothing received yet",
        help: `${props.environment} has received no span yet. Send data with the SDK and the preview shows the value. You can create the rule now.`,
      };
    default:
      return { value: value ?? "No value", ...fires, help: "" };
  }
});

/** Absent while the form is too incomplete to ask for a preview. */
const wouldFire = computed(() => {
  if (pending.value) return "pending";
  if (failed.value) return "error";
  return view.value?.fire;
});
</script>

<template>
  <div>
    <p
      role="status"
      aria-live="polite"
      :aria-busy="pending"
      class="flex flex-wrap items-baseline gap-x-2.5"
      data-testid="alert-rule-preview-verdict"
      :data-would-fire="wouldFire"
    >
      <span v-if="failed" class="text-sm"
        >The preview could not be loaded.</span
      >
      <template v-else-if="view">
        <span class="text-xs text-muted-foreground"
          >Value now, over the last {{ window }}</span
        >
        <span
          :class="[
            'font-mono text-xl font-medium',
            view.tone,
            pending && 'opacity-40',
          ]"
          >{{ view.value }}</span
        >
        <span v-if="pending" class="font-mono text-xs text-muted-foreground"
          >updating…</span
        >
        <span v-else :class="['font-mono text-xs', view.tone]">{{
          view.text
        }}</span>
      </template>
    </p>
    <div
      v-if="failed"
      class="mt-1.5 flex flex-col items-start gap-1.5"
      data-testid="alert-rule-preview-error"
    >
      <p class="text-xs text-muted-foreground">
        The rule is not affected: you can still save it.
      </p>
      <Button
        type="button"
        variant="outline"
        size="sm"
        data-testid="alert-rule-preview-retry"
        @click="preview.retry()"
        >Try again</Button
      >
    </div>
    <div
      v-else-if="loading"
      class="flex flex-col gap-2"
      aria-busy="true"
      data-testid="alert-rule-preview-loading"
    >
      <span class="sr-only">Loading the preview…</span>
      <Skeleton class="h-6 w-1/2" />
      <Skeleton class="h-36 w-full" />
    </div>
    <p
      v-else-if="view?.help && !pending"
      class="mt-1 text-[13px] text-muted-foreground"
    >
      {{ view.help }}
    </p>
    <p v-else-if="!view" class="text-[13px] text-muted-foreground">
      Enter a threshold to see the preview.
    </p>
  </div>
</template>
