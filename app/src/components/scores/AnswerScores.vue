<script setup lang="ts">
/**
 * One row per answer, in the order of the conversation; a row opens the chat on its answer. The link is the
 * question and covers the row, so that the buttons of a row are not inside it.
 */
import { computed } from "vue";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import ScoreByAuthor from "@/components/scores/ScoreByAuthor.vue";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { byField } from "@/lib/score-groups";
import type {
  AnalyticsConversationAnswer,
  AnalyticsConversationScoreField,
} from "@/generated/api/types.gen";

const props = defineProps<{
  answers: AnalyticsConversationAnswer[];
  /** The fields in the order of the project. */
  fields: AnalyticsConversationScoreField[];
  answerTo: (turnRef: string) => RouteLocationRaw;
  /** The names of the judges by evaluator id. */
  judgeNames: ReadonlyMap<string, string>;
  scoredOnly: boolean;
  more: boolean;
  busy: boolean;
  failed: boolean;
}>();
defineEmits<{ "update:scoredOnly": [value: boolean]; more: [] }>();

/** The fields where the judges have to be told apart. */
const severalJudges = computed(
  () =>
    new Set(
      props.fields
        .filter((f) => f.sources.some((s) => s.judges > 1))
        .map((f) => f.fieldId),
    ),
);
const rows = computed(() => {
  const order = props.fields.map((f) => f.fieldId);
  return props.answers.map((a) => ({ ...a, groups: byField(a.scores, order) }));
});
</script>

<template>
  <section aria-labelledby="scores-answers" data-testid="scores-answers">
    <div class="mb-1 flex flex-wrap items-center gap-x-4 gap-y-2">
      <h2 id="scores-answers" class="text-[15px] font-semibold">
        Answer by answer
      </h2>
      <label class="flex items-center gap-2 text-sm">
        <Checkbox
          :model-value="scoredOnly"
          data-testid="scores-only"
          @update:model-value="(v) => $emit('update:scoredOnly', v === true)"
        />
        Only answers with scores
      </label>
    </div>
    <p
      v-if="rows.length === 0"
      class="py-3 text-sm text-muted-foreground"
      data-testid="scores-answers-none"
    >
      No answer has a score.
    </p>
    <ol class="divide-y divide-border border-b border-border">
      <li
        v-for="a in rows"
        :key="a.turnRef"
        class="relative grid grid-cols-[1.75rem_minmax(0,1fr)] gap-x-3 gap-y-1.5 py-3 text-sm hover:bg-muted/40 md:grid-cols-[1.75rem_minmax(12rem,34%)_minmax(0,1fr)]"
        data-testid="scores-answer"
        :data-turn="a.turnRef"
      >
        <span
          class="text-right text-muted-foreground tabular-nums"
          aria-hidden="true"
          >{{ a.seq }}</span
        >
        <RouterLink
          :to="answerTo(a.turnRef)"
          class="self-start outline-none after:absolute after:inset-0 focus-visible:after:ring-[3px] focus-visible:after:ring-ring/50 focus-visible:after:ring-inset"
          data-testid="scores-answer-link"
        >
          <span class="sr-only">Answer {{ a.seq }}: </span>
          <span
            :class="[
              'line-clamp-2 wrap-anywhere',
              a.question === '' && 'text-muted-foreground',
            ]"
            data-testid="scores-question"
            >{{ a.question || "No question to show" }}</span
          >
        </RouterLink>
        <div class="col-start-2 flex min-w-0 flex-col gap-1.5 md:col-start-3">
          <div
            v-for="g in a.groups"
            :key="g.id"
            class="grid grid-cols-[7rem_minmax(0,1fr)] gap-x-3 lg:grid-cols-[11rem_minmax(0,1fr)]"
            data-testid="scores-answer-field"
            :data-field="g.name"
          >
            <span class="wrap-anywhere text-muted-foreground">{{
              g.name
            }}</span>
            <ScoreByAuthor
              :scores="g.scores"
              :judges="severalJudges.has(g.id) ? judgeNames : undefined"
            />
          </div>
          <span v-if="a.scoresTruncated" class="text-xs text-muted-foreground"
            >Not every score of this answer is shown.</span
          >
          <span v-else-if="a.groups.length === 0" class="text-muted-foreground"
            >No scores</span
          >
        </div>
      </li>
    </ol>
    <p v-if="failed" role="alert" class="pt-2 text-sm text-destructive">
      Could not load more answers. Try again.
    </p>
    <Button
      v-if="more"
      variant="outline"
      size="sm"
      class="mt-3"
      :disabled="busy"
      data-testid="scores-answers-more"
      @click="$emit('more')"
      >{{ busy ? "Loading…" : "Show more answers" }}</Button
    >
  </section>
</template>
