<script setup lang="ts">
/**
 * The question and the answer of a turn, under the turn header: each clamped to three lines
 * with a "Show more" button. A missing text is one line that says why (the same lines as the
 * text view). While the texts load, two skeleton rows hold the space so nothing shifts when they arrive.
 */

import { computed, ref, useId, watch } from "vue";
import { useResizeObserver } from "@vueuse/core";
import { Skeleton } from "@/components/ui/skeleton";
import { questionReason, textReason, truncatedNote } from "@/lib/turn-text";
import type {
  AnalyticsTextValue as TextValue,
  AnalyticsTurnText as TurnText,
} from "@/generated/api/types.gen";

const props = defineProps<{
  /** undefined while loading, null when the texts failed to load. */
  text: TurnText | null | undefined;
}>();

/** A part whose texts failed to load. */
const NONE = (label: string, testid: string): Part => ({
  label,
  testid,
  value: null,
  reason: textReason(null, true, 0),
  note: null,
});

interface Part {
  label: string;
  testid: string;
  value: TextValue | null;
  reason: string | null;
  note: string | null;
}

/** The two parts, with their missing-text line and truncation note computed once. */
const parts = computed((): Part[] => {
  const t = props.text;
  if (t === undefined) return [];
  if (t === null) {
    return [NONE("Question", "turn-question"), NONE("Answer", "turn-answer")];
  }
  const make = (
    label: string,
    testid: string,
    value: TextValue,
    reasonOf: typeof textReason,
  ): Part => ({
    label,
    testid,
    value,
    reason: reasonOf(value, t.storeText, t.retentionDays),
    note: truncatedNote(value),
  });
  return [
    make("Question", "turn-question", t.prompt, questionReason),
    make("Answer", "turn-answer", t.answer, textReason),
  ];
});

const ids = { question: useId(), answer: useId() };
const open = ref<Record<string, boolean>>({});
const overflows = ref<Record<string, boolean>>({});
const bodies = ref<Record<string, HTMLElement | null>>({});

function measure(testid: string): void {
  const el = bodies.value[testid];
  if (!el || open.value[testid]) return;
  overflows.value[testid] = el.scrollHeight > el.clientHeight + 1;
}
function setBody(testid: string, el: unknown): void {
  bodies.value[testid] = el instanceof HTMLElement ? el : null;
}
function idOf(testid: string): string {
  return testid === "turn-question" ? ids.question : ids.answer;
}
/** Accessible name of a toggle: "Show more of the question". */
function toggleName(p: Part): string {
  return `${open.value[p.testid] ? "Show less" : "Show more"} of the ${p.label.toLowerCase()}`;
}
const root = ref<HTMLElement | null>(null);
useResizeObserver(root, () => Object.keys(bodies.value).forEach(measure));
watch(
  () => props.text,
  () => Object.keys(bodies.value).forEach(measure),
  { flush: "post" },
);
</script>

<template>
  <div
    ref="root"
    class="flex flex-col gap-1.5 border-b border-border px-3.5 py-2 text-sm"
    data-testid="turn-qa"
  >
    <template v-if="parts.length === 0">
      <div
        v-for="l in ['Question', 'Answer']"
        :key="l"
        class="flex min-w-0 items-center gap-3"
        data-testid="turn-qa-loading"
      >
        <span class="w-16 shrink-0 text-xs text-muted-foreground">{{ l }}</span>
        <Skeleton class="h-5 w-3/4" />
      </div>
    </template>
    <div
      v-for="p in parts"
      :key="p.testid"
      class="flex min-w-0 gap-3"
      :data-testid="p.testid"
    >
      <span class="w-16 shrink-0 text-xs text-muted-foreground">{{
        p.label
      }}</span>
      <div v-if="p.reason !== null" class="min-w-0 text-muted-foreground">
        <p
          class="italic"
          :data-testid="
            p.value?.state === 'not_found' ? 'turn-text-reason' : undefined
          "
        >
          {{ p.reason }}
        </p>
        <span
          v-if="p.note !== null"
          class="text-xs tabular-nums"
          data-testid="turn-qa-truncated"
          >{{ p.note }}</span
        >
      </div>
      <div v-else class="flex min-w-0 flex-1 flex-col items-start gap-0.5">
        <p
          :id="idOf(p.testid)"
          :ref="(el) => setBody(p.testid, el)"
          :class="[
            'w-full break-words whitespace-pre-wrap',
            open[p.testid] ? 'max-h-[50vh] overflow-auto' : 'line-clamp-3',
          ]"
          :tabindex="open[p.testid] ? 0 : undefined"
          data-testid="turn-qa-text"
        >
          {{ p.value?.text }}
        </p>
        <span
          v-if="p.note !== null"
          class="text-xs text-muted-foreground tabular-nums"
          data-testid="turn-qa-truncated"
          >{{ p.note }}</span
        >
        <button
          v-if="overflows[p.testid] || open[p.testid]"
          type="button"
          class="rounded-sm text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
          :aria-label="toggleName(p)"
          :aria-expanded="open[p.testid] === true"
          :aria-controls="idOf(p.testid)"
          data-testid="turn-qa-toggle"
          @click="open[p.testid] = !open[p.testid]"
        >
          {{ open[p.testid] ? "Show less" : "Show more" }}
        </button>
      </div>
    </div>
  </div>
</template>
