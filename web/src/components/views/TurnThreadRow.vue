<script lang="ts">
import { RouterLink, type RouteLocationRaw } from "vue-router";
import { TONE_BAR, type StateTone } from "@/lib/state-tone";
import { formatClock } from "@/lib/format";
import type { TurnSummary } from "#shared/agent-read";
import { turnLabel } from "#shared/display-name";

/** What a row of the turn thread shows, worked out once by the thread. */
export interface ThreadRow {
  turn: TurnSummary;
  tone: StateTone | null;
  /** Names of the issues of the turn, for its accessible text and tooltip. */
  issues: string;
  gap: string | null;
  duration: string | null;
  tokens: string | null;
  current: boolean;
}
</script>

<script setup lang="ts">
/** One turn of the thread: its state dot and a link to the turn, highlighted when it is the open one. */

defineProps<{ row: ThreadRow; to: RouteLocationRaw }>();
</script>

<template>
  <div class="contents">
    <span
      :class="[
        'absolute left-0 top-2.5 size-[11px] rounded-full border',
        row.tone
          ? ['border-transparent', TONE_BAR[row.tone]]
          : 'border-muted-foreground/60 bg-background',
        row.current
          ? 'ring-2 ring-primary ring-offset-2 ring-offset-background'
          : '',
      ]"
      aria-hidden="true"
    />
    <RouterLink
      :to="to"
      :class="[
        'flex flex-wrap items-baseline gap-x-3 gap-y-0.5 rounded-md border px-3 py-1.5 text-sm tabular-nums',
        row.current
          ? 'border-primary bg-accent text-accent-foreground'
          : 'border-transparent text-muted-foreground hover:border-border hover:text-foreground',
      ]"
      :aria-current="row.current ? 'step' : undefined"
      :title="row.issues"
      :data-testid="`turn-tab-${row.turn.ref}`"
      :data-tone="row.tone ?? 'none'"
    >
      <span class="font-medium">{{ turnLabel(row.turn.seq) }}</span>
      <span v-if="row.turn.startedAt !== null">{{
        formatClock(row.turn.startedAt)
      }}</span>
      <span v-if="row.gap !== null">{{ row.gap }}</span>
      <span v-if="row.duration !== null">{{ row.duration }}</span>
      <span v-if="row.tokens !== null">{{ row.tokens }}</span>
      <span
        v-if="row.turn.model"
        class="hidden text-muted-foreground/80 md:inline"
        >{{ row.turn.model }}</span
      >
      <span class="sr-only">: {{ row.issues }}</span>
    </RouterLink>
  </div>
</template>
