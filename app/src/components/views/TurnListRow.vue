<script lang="ts">
import type { Component } from "vue";
import type { RouteLocationRaw } from "vue-router";
import { RouterLink } from "vue-router";
import { TONE_BAR, TONE_TEXT, type StateTone } from "@/lib/state-tone";
import { formatClock } from "@/lib/format";
import { turnLabel } from "#shared/display-name";
import CostAmount from "@/components/views/CostAmount.vue";
import type { AnalyticsTurnSummary as TurnSummary } from "@/generated/api/types.gen";

/** What a row of the turn list shows, worked out once by the list. */
export interface TurnRow {
  turn: TurnSummary;
  tone: Exclude<StateTone, "ok"> | null;
  /** Names of the issues of the turn, for its accessible text and tooltip. */
  issues: string;
  /** The issues of the turn that are present, for the hint chips. */
  hints: { slug: string; label: string; tone: StateTone; icon: Component }[];
  /** Time since the previous turn ended, `+2 min`; null for the first turn or without times. */
  gap: string | null;
  duration: string | null;
  tokens: string | null;
  /** The cost of the turn when it has an amount; without one the row says nothing. */
  cost: TurnSummary["cost"];
  current: boolean;
  to: RouteLocationRaw;
}
</script>

<script setup lang="ts">
/**
 * One turn of the list: a state dot, `Turn N · time · duration`, its tokens, cost and model, and a chip
 * for each issue the server found (stale context, missing retrieval, failed tool or retrieval). The
 * row never shows the text of the turn. It is a link to the turn, highlighted when it is open.
 */

defineProps<{ row: TurnRow; strip?: boolean }>();
</script>

<template>
  <RouterLink
    :to="row.to"
    :class="[
      'flex flex-col gap-0.5 border-border px-3.5 py-2 text-[13px] tabular-nums outline-none focus-visible:bg-accent/40',
      strip ? 'min-w-56 shrink-0 border-r' : 'border-b',
      row.current
        ? 'bg-accent text-accent-foreground shadow-[inset_2px_0_0_var(--primary)]'
        : 'text-muted-foreground hover:bg-accent/40 hover:text-foreground',
    ]"
    :aria-current="row.current ? 'step' : undefined"
    :title="row.issues"
    :data-testid="`turn-tab-${row.turn.ref}`"
    :data-tone="row.tone ?? 'none'"
  >
    <span class="flex items-center gap-2">
      <span
        :class="[
          'size-2 shrink-0 rounded-full border',
          row.tone
            ? ['border-transparent', TONE_BAR[row.tone]]
            : 'border-muted-foreground/60',
        ]"
        aria-hidden="true"
      />
      <span class="font-medium text-foreground">{{
        turnLabel(row.turn.seq)
      }}</span>
      <span v-if="row.turn.startedAt !== null">{{
        formatClock(row.turn.startedAt)
      }}</span>
      <span v-if="row.gap !== null">{{ row.gap }}</span>
      <span v-if="row.duration !== null">{{ row.duration }}</span>
      <span
        v-if="row.turn.status === 'error'"
        :class="['ml-auto text-xs', TONE_TEXT.failed]"
        data-testid="turn-row-failed"
        >Failed</span
      >
    </span>
    <span
      v-if="row.tokens !== null || row.cost !== null || row.turn.model"
      class="truncate pl-4 text-xs text-muted-foreground"
      ><template v-if="row.tokens !== null">{{ row.tokens }}</template
      ><template v-if="row.cost !== null"
        ><template v-if="row.tokens !== null"> · </template
        ><CostAmount :cost="row.cost" data-testid="turn-row-cost" /></template
      ><template v-if="row.turn.model"
        ><template v-if="row.tokens !== null || row.cost !== null"> · </template
        >{{ row.turn.model }}</template
      ></span
    >
    <span v-if="row.hints.length > 0" class="flex flex-wrap gap-x-3 pl-4">
      <span
        v-for="h in row.hints"
        :key="h.slug"
        :class="['inline-flex items-center gap-1 text-xs', TONE_TEXT[h.tone]]"
        data-testid="turn-row-hint"
        :data-issue="h.slug"
      >
        <component :is="h.icon" class="size-3" aria-hidden="true" />{{
          h.label
        }}
      </span>
    </span>
    <span class="sr-only">: {{ row.issues }}</span>
  </RouterLink>
</template>
