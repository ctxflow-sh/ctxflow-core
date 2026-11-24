<script setup lang="ts">
/**
 * One quiet line for every not-available item that shares the same missing signal (R4 H10).
 * It always says the items are not available and why, lists them when opened, and never shows a
 * 0. When the signal was seen before and stopped, it is a regression: shown open and in warning.
 */
import { ChevronRight, PlugZap, TriangleAlert } from "@lucide/vue";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import type { MissingSignal } from "@/components/views/UnavailableBanner.vue";
import { formatDateTime } from "@/lib/format";
import type { HiddenItem } from "@/lib/signals";

const props = defineProps<{
  signal: MissingSignal;
  /** The part of the product the signal feeds, e.g. "Tool metrics". */
  title: string;
  /** Why, in the words of the agent: "this agent reports no tool spans". */
  cause: string;
  /** Plural noun of the hidden items: "metrics", "omission kinds", "steps". */
  noun: string;
  items: HiddenItem[];
  /** Last time the signal was seen in the environment; null = never. */
  lastSeen?: string | null;
  testid?: string;
}>();

/** `1 step`, `2 steps`: the plural noun minus its final s for one item. */
const noun = computed(() =>
  props.items.length === 1 ? props.noun.replace(/s$/, "") : props.noun,
);
const regression = computed(() => props.lastSeen != null);
</script>

<template>
  <details
    :open="regression"
    :class="[
      'group rounded-md border border-dashed text-sm',
      regression
        ? 'border-warning/60 bg-warning/5'
        : 'border-border bg-muted/20',
    ]"
    :data-testid="testid ?? 'signal-group'"
    :data-signal="signal.signal"
    :data-regression="regression"
  >
    <summary
      class="flex cursor-pointer list-none flex-wrap items-center gap-x-2 gap-y-0.5 rounded-md px-3 py-1.5 text-[13px] text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden"
    >
      <ChevronRight
        class="size-3.5 transition-transform group-open:rotate-90"
        aria-hidden="true"
      />
      <TriangleAlert
        v-if="regression"
        class="size-3.5 text-warning"
        aria-hidden="true"
      />
      <PlugZap v-else class="size-3.5" aria-hidden="true" />
      <span :class="regression ? 'text-foreground' : ''"
        >{{ title }}: {{ cause }}
        <span class="font-mono text-xs">({{ signal.signal }})</span></span
      >
      <span class="text-muted-foreground" data-testid="signal-group-count"
        >· {{ items.length }} {{ noun }} hidden</span
      >
      <span
        class="ml-auto font-mono text-[11px] tracking-wider uppercase group-open:hidden"
        >show</span
      >
      <span
        class="ml-auto hidden font-mono text-[11px] tracking-wider uppercase group-open:inline"
        >hide</span
      >
    </summary>
    <div class="border-t border-dashed border-border px-3 py-2.5">
      <p
        v-if="lastSeen != null"
        class="mb-2 text-[13px] text-warning"
        data-testid="signal-group-regression"
      >
        {{ signal.signal }} {{ signal.name }} was seen until
        {{ formatDateTime(lastSeen) }} UTC and stopped. Check the
        instrumentation of the agent.
      </p>
      <ul class="flex flex-col gap-1.5">
        <li
          v-for="i in items"
          :key="i.code"
          class="flex flex-wrap items-baseline gap-x-2 text-[13px]"
          data-testid="signal-group-item"
          :data-code="i.code"
        >
          <code class="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]">{{
            i.code
          }}</code>
          <span>{{ i.label }}</span>
          <span class="font-mono text-xs text-muted-foreground">n/a</span>
        </li>
      </ul>
      <p class="mt-2 text-xs text-muted-foreground">
        Needs
        <span class="text-foreground"
          >{{ signal.signal }} {{ signal.name }}</span
        >: <DocLinkedText :text="signal.unlockedBy" :code="signal.signal" />.
      </p>
    </div>
  </details>
</template>
