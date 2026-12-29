<script setup lang="ts">
/**
 * One row per field with scores: its scale with one mark per source, then each source on its own line (average or
 * like share, count and daily series). A text field has counts only. The field name opens its scores.
 */
import { RouterLink, type RouteLocationRaw } from "vue-router";
import ScoreMark from "@/components/scores/ScoreMark.vue";
import ScoreTrack from "@/components/scores/ScoreTrack.vue";
import Sparkline from "@/components/views/Sparkline.vue";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  averageText,
  seriesText,
  type FieldOverview,
} from "@/lib/score-overview";
import { SOURCE_LABELS, VALUE_TYPE_LABELS } from "@/lib/scores";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import { countOf } from "@/lib/format";

defineProps<{
  /** What the fields are about, as the first column says it. */
  heading: string;
  fields: FieldOverview[];
  /** Id of the field whose scores are open. */
  selected: string | null;
  /** The URL that opens the scores of a field. */
  linkTo: (fieldId: string) => RouteLocationRaw;
}>();

function marks(field: FieldOverview) {
  return field.sources.flatMap((s) =>
    s.average === null
      ? []
      : [
          {
            id: s.source,
            source: s.source,
            position: s.average,
            label: `${SOURCE_LABELS[s.source]} ${averageText(s.valueType, s.average)}`,
          },
        ],
  );
}
</script>

<template>
  <Table :class="CARD_TABLE">
    <TableHeader :class="CARD_HEAD">
      <TableRow>
        <TableHead>{{ heading }}</TableHead>
        <TableHead>Average</TableHead>
        <TableHead>By source, by day</TableHead>
        <TableHead class="text-right">Scores</TableHead>
      </TableRow>
    </TableHeader>
    <TableBody :class="CARD_BODY">
      <TableRow
        v-for="f in fields"
        :key="f.id"
        :class="[CARD_ROW, selected === f.id && 'bg-accent/60']"
        data-testid="evals-score-row"
        :data-field="f.name"
      >
        <TableCell :class="CARD_CELL">
          <RouterLink
            :to="linkTo(f.id)"
            class="-my-0.5 inline-block rounded-sm py-0.5 font-semibold underline-offset-4 outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
            :aria-current="selected === f.id ? 'true' : undefined"
            data-testid="evals-field-link"
            >{{ f.name }}</RouterLink
          >
          <span class="block text-xs text-muted-foreground">
            {{ VALUE_TYPE_LABELS[f.valueType]
            }}{{ f.archived ? " · removed" : "" }}
          </span>
        </TableCell>
        <TableCell
          :class="CARD_CELL"
          class="w-56 max-md:col-span-2 max-md:row-start-2 max-md:w-auto"
        >
          <ScoreTrack v-if="f.valueType !== 'text'" :marks="marks(f)" />
          <span v-else class="text-muted-foreground">No average</span>
        </TableCell>
        <TableCell :class="CARD_CELL" class="max-md:col-span-2">
          <ul class="flex flex-col gap-1">
            <li
              v-for="s in f.sources"
              :key="s.source"
              class="flex items-center gap-2"
              data-testid="evals-score-source"
              :data-source="s.source"
            >
              <ScoreMark :source="s.source" />
              <span class="w-20 shrink-0">{{ SOURCE_LABELS[s.source] }}</span>
              <span
                v-if="s.average !== null"
                class="w-20 shrink-0 tabular-nums max-md:w-16"
                data-testid="evals-score-average"
                >{{ averageText(s.valueType, s.average) }}</span
              >
              <span
                class="w-20 shrink-0 text-xs text-muted-foreground tabular-nums max-md:w-16"
                data-testid="evals-score-count"
                >{{ countOf(s.count, "score") }}</span
              >
              <span
                v-if="s.average !== null"
                role="img"
                class="flex min-w-0 [&>svg]:max-w-full"
                :aria-label="`${SOURCE_LABELS[s.source]}. ${seriesText(s)}`"
                :title="seriesText(s)"
                data-testid="evals-score-series"
              >
                <Sparkline
                  :values="s.days.map((d) => d.average)"
                  :max="1"
                  :width="110"
                />
              </span>
            </li>
          </ul>
        </TableCell>
        <TableCell
          :class="[CARD_CELL, CARD_LABELLED]"
          class="text-right tabular-nums max-md:col-start-2 max-md:row-start-1"
          data-label="Scores"
          data-testid="evals-score-total"
          >{{ f.count }}</TableCell
        >
      </TableRow>
    </TableBody>
  </Table>
</template>
