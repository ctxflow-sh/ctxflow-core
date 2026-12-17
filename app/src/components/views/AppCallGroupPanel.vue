<script setup lang="ts">
/**
 * The detail of one App calls group, the body of its wide, short panel: its counts and latencies in
 * one row of compact figures and its calls, newest first, a page at a time. The link to the traces of
 * its service is in the header of the panel (the page).
 */

import type { AppCallGroup } from "#shared/data-views";
import AppCallGroupCalls from "@/components/views/AppCallGroupCalls.vue";
import { countText } from "@/lib/app-call-group";
import { TONE_TEXT, type StateTone } from "@/lib/state-tone";
import { formatStat } from "@/lib/turn-view";
import { computed } from "vue";

const props = defineProps<{
  group: AppCallGroup;
  /** `from` and `to` of the window the groups were counted in. */
  window: { from: string; to: string };
  environmentId: string;
}>();

const figures = computed<
  { title: string; value: string | number; tone: StateTone }[]
>(() => [
  { title: "Calls", value: props.group.calls, tone: "neutral" },
  { title: "Reads", value: countText(props.group.reads), tone: "neutral" },
  { title: "Writes", value: countText(props.group.writes), tone: "neutral" },
  {
    title: "Errors",
    value: props.group.errors,
    tone: props.group.errors > 0 ? "failed" : "neutral",
  },
  { title: "Median", value: formatStat(props.group.medianMs), tone: "neutral" },
  { title: "p95", value: formatStat(props.group.p95Ms), tone: "neutral" },
]);
</script>

<template>
  <div data-testid="app-call-detail">
    <div
      class="grid grid-cols-3 border-b border-border sm:grid-cols-6"
      data-testid="kpi-strip"
    >
      <article
        v-for="f in figures"
        :key="f.title"
        class="min-w-0 border-r border-b border-border px-3.5 py-1.5 sm:border-b-0 sm:last:border-r-0"
        data-testid="app-call-kpi"
        :data-tone="f.tone"
      >
        <h3
          class="truncate text-xs text-muted-foreground"
          data-testid="card-title"
        >
          {{ f.title }}
        </h3>
        <p
          :class="[
            'truncate text-base font-semibold tracking-[-0.01em] tabular-nums',
            f.tone === 'neutral' ? 'text-foreground' : TONE_TEXT[f.tone],
          ]"
          data-testid="card-value"
        >
          {{ f.value }}
        </p>
      </article>
    </div>
    <AppCallGroupCalls
      :group="group"
      :window="window"
      :environment-id="environmentId"
    />
  </div>
</template>
