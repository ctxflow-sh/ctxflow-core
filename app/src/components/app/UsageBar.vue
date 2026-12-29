<script setup lang="ts">
/**
 * Bar of the month usage. `scale` is the value where the bar is full; `mark` puts a tick at a
 * value (the quota under a higher hard cap). With `included` set (metered plan) the part over it
 * is drawn in amber and the part under it in primary, with a tick at the limit.
 */
import { computed } from "vue";
import { Progress } from "@/components/ui/progress";
import { cn } from "@/lib/utils";

const props = defineProps<{
  spans: number;
  scale: number;
  tone?: "primary" | "warning" | "destructive";
  mark?: number | null;
  included?: number | null;
  label: string;
  class?: string;
}>();

const pct = (v: number) =>
  props.scale > 0 ? Math.min(100, (v / props.scale) * 100) : 0;
const overIncluded = computed(
  () => props.included != null && props.spans > props.included,
);
const tick = computed(() => {
  if (overIncluded.value) return pct(props.included ?? 0);
  return props.mark != null ? pct(props.mark) : null;
});
const toneClass = computed(() => {
  if (overIncluded.value)
    return "bg-warning/20 [&_[data-slot=progress-indicator]]:bg-warning";
  if (props.tone === "destructive")
    return "bg-destructive/20 [&_[data-slot=progress-indicator]]:bg-destructive";
  if (props.tone === "warning")
    return "bg-warning/20 [&_[data-slot=progress-indicator]]:bg-warning";
  return "";
});
</script>

<template>
  <div :class="cn('relative', props.class)" :title="label">
    <Progress
      :model-value="pct(spans)"
      :aria-label="label"
      :class="['h-1.5', toneClass]"
    />
    <Progress
      v-if="overIncluded"
      :model-value="pct(included ?? 0)"
      aria-hidden="true"
      class="absolute inset-0 h-1.5 bg-transparent"
    />
    <span
      v-if="tick !== null"
      class="absolute top-[-3px] h-3 w-px bg-foreground/60"
      :style="{ left: `${tick}%` }"
      aria-hidden="true"
    />
  </div>
</template>
