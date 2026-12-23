<script setup lang="ts">
/**
 * The current scores of one field on one target: each value with the mark and the name of who gave it, and under
 * it what they wrote about it.
 */
import ScoreComment from "@/components/scores/ScoreComment.vue";
import ScoreMark from "@/components/scores/ScoreMark.vue";
import { scoreAuthor, scoreValueText, SOURCE_LABELS } from "@/lib/scores";
import type { ScoreBody } from "@/generated/api/types.gen";

const props = defineProps<{
  scores: readonly ScoreBody[];
  /** Names the judges by their evaluator id: given where a field has more than one. */
  judges?: ReadonlyMap<string, string>;
}>();

/** A note is quoted, so that it reads as what somebody wrote. */
const shown = (score: ScoreBody): string =>
  score.valueType === "text" && score.text !== null
    ? `“${score.text}”`
    : scoreValueText(score);

function author(score: ScoreBody): string {
  const judge =
    score.source === "judge" ? props.judges?.get(score.author) : undefined;
  return judge === undefined
    ? scoreAuthor(score)
    : `${SOURCE_LABELS.judge} · ${judge}`;
}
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
          >{{ author(s) }}</span
        >
        <ScoreComment v-if="s.comment" :text="s.comment" />
        <span
          v-else-if="s.textExpired && s.valueType !== 'text'"
          class="block text-muted-foreground"
          data-testid="score-comment-expired"
          >Comment expired.</span
        >
      </span>
    </span>
  </span>
</template>
