<script setup lang="ts">
/**
 * The figures of all the answers of a conversation: one row per field and one column per kind of author, which
 * are never averaged together. On a phone each field is a card.
 */
import ScoreMark from "@/components/scores/ScoreMark.vue";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { countOf, plural } from "@/lib/format";
import { SCORE_SOURCES, SOURCE_LABELS, type ScoreSource } from "@/lib/scores";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import type {
  AnalyticsConversationScoreField as Field,
  AnalyticsConversationScoreSource as Source,
} from "@/generated/api/types.gen";

defineProps<{
  fields: Field[];
  /** Answers with a score, of `total`. */
  scored: number;
  total: number;
}>();

const HEADINGS: Record<ScoreSource, string> = {
  ...SOURCE_LABELS,
  human: "People",
};

/** The figures of a field by each kind of author, in the order of the columns. */
const cells = (
  field: Field,
): { source: ScoreSource; figures: Source | undefined }[] =>
  SCORE_SOURCES.map((source) => ({
    source,
    figures: field.sources.find((s) => s.source === source),
  }));

function figure(field: Field, s: Source): string {
  if (field.valueType === "text") return countOf(s.scores, "note");
  if (field.valueType === "like")
    return [
      ...(s.likes > 0 ? [countOf(s.likes, "like")] : []),
      ...(s.dislikes > 0 ? [countOf(s.dislikes, "dislike")] : []),
    ].join(", ");
  return s.average === null ? "No value" : s.average.toFixed(2);
}
</script>

<template>
  <section aria-labelledby="scores-summary" data-testid="scores-summary">
    <h2 id="scores-summary" class="text-[15px] font-semibold">All answers</h2>
    <p class="text-[13px] text-muted-foreground" data-testid="scores-answered">
      {{ scored }} of {{ plural(total, "answer has", "answers have") }} a score.
      Each kind of author has its own average.
    </p>
    <div class="mb-2 text-[13px] text-muted-foreground">
      <slot />
    </div>
    <Table :class="CARD_TABLE" aria-labelledby="scores-summary">
      <TableHeader :class="CARD_HEAD">
        <TableRow>
          <TableHead>Field</TableHead>
          <TableHead v-for="source in SCORE_SOURCES" :key="source">
            <span class="inline-flex items-center gap-1.5"
              ><ScoreMark :source="source" class="size-2!" />{{
                HEADINGS[source]
              }}</span
            >
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody :class="CARD_BODY">
        <TableRow
          v-for="f in fields"
          :key="f.fieldId"
          :class="CARD_ROW"
          data-testid="scores-summary-row"
          :data-field="f.field"
        >
          <TableCell :class="CARD_CELL" class="align-top max-md:col-span-2">
            <span class="font-semibold wrap-anywhere">{{ f.field }}</span>
            <span
              v-if="f.differing > 0"
              class="block text-xs whitespace-normal text-warning"
              data-testid="scores-differ"
              >People and judge differ on
              {{ countOf(f.differing, "answer") }}</span
            >
          </TableCell>
          <TableCell
            v-for="{ source, figures } in cells(f)"
            :key="source"
            :class="[CARD_CELL, CARD_LABELLED]"
            class="align-top tabular-nums max-md:col-span-2"
            :data-label="`${HEADINGS[source]}:`"
            data-testid="scores-summary-cell"
            :data-source="source"
          >
            <template v-if="figures">
              {{ figure(f, figures) }}
              <span class="block text-xs text-muted-foreground max-md:inline">{{
                countOf(figures.answers, "answer")
              }}</span>
            </template>
            <span v-else class="text-muted-foreground">None</span>
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>
  </section>
</template>
