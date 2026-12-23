<script setup lang="ts">
/** What each mark of a score track means, as visible text. */
import ScoreMark from "@/components/scores/ScoreMark.vue";
import { SCORE_SOURCES, SOURCE_LABELS } from "@/lib/scores";
</script>

<template>
  <ul
    class="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground"
    aria-label="Marks of the score track"
    data-testid="score-legend"
  >
    <li v-for="s in SCORE_SOURCES" :key="s" class="flex items-center gap-1.5">
      <ScoreMark :source="s" />{{ SOURCE_LABELS[s] }}
    </li>
  </ul>
</template>
