<script setup lang="ts">
/**
 * The question and the answer of a turn, under the turn header: each clamped to three lines
 * with a "Show more" button. A missing text is one line that says why (the same lines as the
 * text view). While the texts load nothing shows, so a fast response does not flash.
 */

import { computed, ref, useId, watch } from "vue";
import { useResizeObserver } from "@vueuse/core";
import type { TextValue, TurnText } from "#shared/turn-text";
import { textReason } from "@/lib/turn-text";

const props = defineProps<{
  /** undefined while loading, null when the texts failed to load. */
  text: TurnText | null | undefined;
}>();

const parts = computed(() => {
  const t = props.text;
  if (t === undefined) return [];
  const pick = (
    label: string,
    testid: string,
    v: TextValue | null,
  ): { label: string; testid: string; value: TextValue | null } => ({
    label,
    testid,
    value: v,
  });
  return [
    pick("Question", "turn-question", t?.prompt ?? null),
    pick("Answer", "turn-answer", t?.answer ?? null),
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
function reasonOf(v: TextValue | null): string | null {
  return textReason(
    v,
    props.text?.storeText ?? true,
    props.text?.retentionDays ?? 0,
  );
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
    v-if="parts.length > 0"
    ref="root"
    class="flex flex-col gap-1.5 border-b border-border px-3.5 py-2 text-sm"
    data-testid="turn-qa"
  >
    <div
      v-for="p in parts"
      :key="p.testid"
      class="flex min-w-0 gap-3"
      :data-testid="p.testid"
    >
      <span class="w-16 shrink-0 text-xs text-muted-foreground">{{
        p.label
      }}</span>
      <p
        v-if="reasonOf(p.value) !== null"
        class="min-w-0 text-muted-foreground italic"
      >
        {{ reasonOf(p.value) }}
      </p>
      <div v-else class="flex min-w-0 flex-1 flex-col items-start gap-0.5">
        <p
          :id="idOf(p.testid)"
          :ref="(el) => setBody(p.testid, el)"
          :class="[
            'w-full break-words whitespace-pre-wrap',
            open[p.testid] ? '' : 'line-clamp-3',
          ]"
          data-testid="turn-qa-text"
        >
          {{ p.value?.text }}
        </p>
        <button
          v-if="overflows[p.testid] || open[p.testid]"
          type="button"
          class="rounded-sm text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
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
