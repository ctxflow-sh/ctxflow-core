<script setup lang="ts">
/** What the lines and the states of a graph mean: a row of samples and words. The step graph adds its own controls in the slot. */
import {
  EDGE_STROKE,
  LEGEND_DASH,
  NODE_LOOK,
  type LegendItem,
} from "@/lib/graph-style";
import { TONE_TEXT } from "@/lib/state-tone";

defineProps<{ items: LegendItem[]; testid: string }>();

/** Stroke class of a line sample: the data colour, or the dotted order line. */
const strokeOf = (line: keyof typeof LEGEND_DASH): string =>
  line === "dotted" ? EDGE_STROKE.dotted : EDGE_STROKE.data;
</script>

<template>
  <div
    class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground"
    :data-testid="testid"
  >
    <span v-for="i in items" :key="i.label" class="flex items-center gap-1.5">
      <svg v-if="i.line" class="h-2 w-7" aria-hidden="true">
        <line
          x1="0"
          y1="4"
          x2="28"
          y2="4"
          :class="strokeOf(i.line)"
          stroke-width="2"
          :stroke-dasharray="LEGEND_DASH[i.line]"
          :stroke-linecap="i.line === 'dotted' ? 'round' : undefined"
        />
      </svg>
      <span
        v-else-if="i.state"
        :class="[
          'inline-flex size-4 items-center justify-center rounded-sm border bg-card',
          NODE_LOOK[i.state.look],
        ]"
        aria-hidden="true"
      >
        <component
          :is="i.state.icon"
          :class="['size-3', TONE_TEXT[i.state.tone]]"
        />
      </span>
      {{ i.label }}
    </span>
    <slot />
  </div>
</template>
