<script setup lang="ts">
/** Turns of a conversation as links, the open one marked. */
import type { RouteLocationRaw } from "vue-router";
import type { TurnSummary } from "#shared/agent-read";

defineProps<{
  turns: TurnSummary[];
  /** Id of the turn being shown. */
  currentId: number;
  /** Where a turn leads. */
  turnTo: (turn: TurnSummary) => RouteLocationRaw;
}>();
</script>

<template>
  <div class="mb-6 flex flex-wrap gap-1.5" data-testid="turn-tabs">
    <NuxtLink
      v-for="t in turns"
      :key="t.id"
      :to="turnTo(t)"
      :class="[
        'rounded-md border px-2.5 py-1 font-mono text-xs',
        t.id === currentId
          ? 'border-primary bg-accent text-accent-foreground'
          : 'border-border text-muted-foreground hover:text-foreground',
      ]"
      :aria-current="t.id === currentId ? 'step' : undefined"
      :data-testid="`turn-tab-${t.id}`"
      >Turn {{ t.seq ?? t.id }}</NuxtLink
    >
  </div>
</template>
