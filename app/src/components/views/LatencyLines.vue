<script setup lang="ts">
/** Which latency lines the charts draw: one toggle per line, and one at least stays on. */
import { LATENCY_LINES, type LatencyLineKey } from "@/lib/latency-lines";

const shown = defineModel<LatencyLineKey[]>({ required: true });
defineProps<{ disabled?: boolean }>();

function toggle(key: LatencyLineKey): void {
  const next = shown.value.includes(key)
    ? shown.value.filter((k) => k !== key)
    : [...shown.value, key];
  if (next.length > 0) shown.value = next;
}
</script>

<template>
  <div
    class="flex flex-wrap gap-1.5 px-3.5 py-2"
    role="group"
    aria-label="Lines"
  >
    <button
      v-for="l in LATENCY_LINES"
      :key="l.key"
      type="button"
      class="inline-flex items-center gap-1.5 rounded-full border border-border px-2.5 py-1 text-xs outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 disabled:opacity-55"
      :class="
        shown.includes(l.key)
          ? 'bg-muted text-foreground'
          : 'text-muted-foreground'
      "
      :disabled="disabled"
      :aria-pressed="shown.includes(l.key)"
      :data-testid="`latency-line-${l.key}`"
      @click="toggle(l.key)"
    >
      <!-- The mark of the line in the chart: its colour, thickness and dash. -->
      <svg
        class="h-1.5 w-6 shrink-0"
        :class="!shown.includes(l.key) && 'opacity-40'"
        aria-hidden="true"
      >
        <line
          x1="0"
          y1="3"
          x2="100%"
          y2="3"
          :stroke="l.color"
          :stroke-width="l.width"
          :stroke-dasharray="l.dash?.join(' ')"
        />
      </svg>
      {{ l.label }}
    </button>
  </div>
</template>
