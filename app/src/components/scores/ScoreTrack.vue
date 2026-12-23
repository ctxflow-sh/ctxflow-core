<script setup lang="ts">
/**
 * The 0 to 1 scale of one field, with one mark per score placed by its value (like is 1, dislike 0), so a
 * disagreement shows without reading numbers. Marks too close to sit side by side take one of three lanes;
 * the ones that do not fit are counted beside the scale (the list has every value).
 */
import { computed } from "vue";
import ScoreMark from "@/components/scores/ScoreMark.vue";
import { SCORE_SOURCES, SOURCE_LABELS, type ScoreSource } from "@/lib/scores";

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

/** Offsets of the lanes, in pixels: the middle one is taken first. */
const LANES = [0, -9, 9];
/** The closest two marks of a lane can be, as a part of the scale: a mark over the narrowest scale. */
const GAP = 0.085;
/** Above this many marks the scale is read as counts by source. */
const LISTED = 8;

const placed = computed(() => {
  const last = LANES.map(() => -1);
  return [...props.marks]
    .sort((a, b) => a.position - b.position)
    .flatMap((mark) => {
      const lane = last.findIndex((at) => at < 0 || mark.position - at >= GAP);
      const offset = LANES[lane];
      if (offset === undefined) return [];
      last[lane] = mark.position;
      return [{ ...mark, offset }];
    });
});
const hidden = computed(() => props.marks.length - placed.value.length);
const summary = computed(() => {
  if (props.marks.length <= LISTED)
    return props.marks.map((m) => m.label).join(", ");
  const counts = SCORE_SOURCES.flatMap((source) => {
    const n = props.marks.filter((m) => m.source === source).length;
    return n === 0 ? [] : [`${SOURCE_LABELS[source]} ${n}`];
  });
  return `${props.marks.length} scores: ${counts.join(", ")}`;
});
</script>

<template>
  <div
    role="img"
    :aria-label="summary"
    class="flex h-[30px] min-w-24 items-center gap-1.5"
    data-testid="score-track"
  >
    <div class="relative mx-1.5 h-full min-w-0 flex-1">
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
        data-testid="score-mark"
      >
        <ScoreMark :source="m.source" />
      </span>
    </div>
    <span
      v-if="hidden > 0"
      class="shrink-0 text-xs text-muted-foreground tabular-nums"
      data-testid="score-track-more"
      >+{{ hidden }}</span
    >
  </div>
</template>
