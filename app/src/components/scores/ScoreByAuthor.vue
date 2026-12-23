<script setup lang="ts">
/** The current scores of one field on one target: each value with the mark and the name of who gave it. */
import ScoreMark from "@/components/scores/ScoreMark.vue";
import { scoreAuthor, scoreValueText } from "@/lib/scores";
import type { ScoreBody } from "@/generated/api/types.gen";

defineProps<{ scores: readonly ScoreBody[] }>();

/** A note is quoted, so that it reads as what somebody wrote. */
const shown = (score: ScoreBody): string =>
  score.valueType === "text" && score.text !== null
    ? `“${score.text}”`
    : scoreValueText(score);
</script>

<template>
  <span class="flex min-w-0 flex-wrap gap-x-4 gap-y-1">
    <span
      v-for="s in scores"
      :key="s.id"
      class="flex max-w-full min-w-0 items-start gap-1.5"
      data-testid="score-by-author"
      :data-source="s.source"
    >
      <ScoreMark :source="s.source" class="mt-1.5 size-2!" />
      <span class="min-w-0 wrap-anywhere">
        <span
          class="whitespace-pre-wrap tabular-nums"
          data-testid="score-value"
          >{{ shown(s) }}</span
        >
        <span
          class="ml-1.5 text-xs text-muted-foreground"
          data-testid="score-author"
          >{{ scoreAuthor(s) }}</span
        >
      </span>
    </span>
  </span>
</template>
