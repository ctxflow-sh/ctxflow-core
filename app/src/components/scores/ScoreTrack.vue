<script setup lang="ts">
/**
 * The 0 to 1 scale of one field, with one mark per score placed by its value (like is 1, dislike 0), so a
 * disagreement shows without reading numbers. Marks on the same value are spread up and down.
 */
import { computed } from "vue";
import ScoreMark from "@/components/scores/ScoreMark.vue";
import type { ScoreSource } from "@/lib/scores";

const props = defineProps<{
  marks: {
    id: string;
    source: ScoreSource;
    /** 0 to 1. */
    position: number;
    /** Who and what, read by assistive technology and shown on hover. */
    label: string;
  }[];
}>();

/** Pixels between two marks on the same value. */
const SPREAD = 7;

const placed = computed(() => {
  const at = (position: number) => position.toFixed(2);
  return props.marks.map((mark, i) => {
    const same = props.marks.filter(
      (m) => at(m.position) === at(mark.position),
    );
    const index = props.marks
      .slice(0, i)
      .filter((m) => at(m.position) === at(mark.position)).length;
    return { ...mark, offset: (index - (same.length - 1) / 2) * SPREAD };
  });
});
const summary = computed(() => props.marks.map((m) => m.label).join(", "));
</script>

<template>
  <div
    role="img"
    :aria-label="summary"
    class="mx-1.5 h-6 min-w-24"
    data-testid="score-track"
  >
    <div class="relative h-full">
      <div
        class="absolute inset-x-0 top-1/2 h-0.5 -translate-y-1/2 bg-border"
      />
      <span
        v-for="m in placed"
        :key="m.id"
        class="absolute flex size-3 -translate-x-1/2 -translate-y-1/2"
        :style="{
          left: `${m.position * 100}%`,
          top: `calc(50% + ${m.offset}px)`,
        }"
        :title="m.label"
      >
        <ScoreMark :source="m.source" />
      </span>
    </div>
  </div>
</template>
