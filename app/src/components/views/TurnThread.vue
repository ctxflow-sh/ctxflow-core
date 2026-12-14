<script setup lang="ts">
/**
 * The turns of a conversation as one vertical thread. Each turn is a row with a state dot (red
 * failed tool, amber stale or missing retrieval, hollow when clean), its label, start time, gap
 * since the previous turn, duration, tokens and model. The open turn is the highlighted row and
 * its detail (the default slot) renders directly under it; the other rows link to their turn.
 * Without a conversation of several turns only the slot renders. Previous / next buttons and the
 * keys ← → (also k j) move between turns.
 */

import { computed } from "vue";
import { ChevronLeft, ChevronRight } from "@lucide/vue";
import { useEventListener } from "@vueuse/core";
import { RouterLink, useRouter, type RouteLocationRaw } from "vue-router";
import { ISSUE_LIST } from "@/lib/issues";
import { formatSpan } from "@/lib/format";
import { tabTone } from "@/lib/turn-view";
import type { TurnSummary } from "#shared/agent-read";
import TurnThreadRow, {
  type ThreadRow,
} from "@/components/views/TurnThreadRow.vue";

const router = useRouter();
const props = defineProps<{
  /** A window of turns around the open one, for the rows; empty when it could not be loaded. */
  turns: TurnSummary[];
  currentId: string;
  /** Previous and next turn, from the server: the thread never decides them. */
  prevRef: string | null;
  nextRef: string | null;
  /** 1-based position of the open turn and the turns of the conversation. */
  position: number;
  turnCount: number;
  turnTo: (turnRef: string) => RouteLocationRaw;
}>();

const index = computed(() =>
  props.turns.findIndex((t) => t.id === props.currentId),
);
/** Turns of the conversation outside the window, on each side (the thread shows only a window). */
const hiddenBefore = computed(() =>
  index.value < 0 ? 0 : props.position - 1 - index.value,
);
const hiddenAfter = computed(() =>
  index.value < 0
    ? 0
    : props.turnCount - props.position - (props.turns.length - 1 - index.value),
);
const threaded = computed(() => props.turnCount > 1);
const fmt = new Intl.NumberFormat("en-GB");
const steps = computed(() => [
  {
    ref: props.prevRef,
    icon: ChevronLeft,
    label: "Previous turn",
    keys: "ArrowLeft",
    title: "Previous turn (←)",
    testid: "turn-prev",
  },
  {
    ref: props.nextRef,
    icon: ChevronRight,
    label: "Next turn",
    keys: "ArrowRight",
    title: "Next turn (→)",
    testid: "turn-next",
  },
]);

/** Names of the issues of a turn, for its accessible label and tooltip; "Not measured" is not "No issues". */
function issuesOf(turn: TurnSummary): string {
  const names = ISSUE_LIST.filter(
    (i) => (turn.omissionsByKind[i.kind] ?? 0) > 0,
  ).map((i) => i.label);
  const kinds = Object.values(turn.omissionsByKind);
  const partial = kinds.some((n) => n === null);
  if (names.length > 0) {
    return partial
      ? `${names.join(", ")}; some kinds not measured`
      : names.join(", ");
  }
  if (kinds.every((n) => n === null)) return "Issues not measured here";
  return partial ? "No issues found; some kinds not measured" : "No issues";
}

/** A row with the classes of its line. */
interface Row extends ThreadRow {
  line: string;
}

/** `1,204 in · 86 out`; a null side is left out. */
function tokensOf(t: TurnSummary): string | null {
  const parts = [
    t.tokensIn === null ? null : `${fmt.format(t.tokensIn)} in`,
    t.tokensOut === null ? null : `${fmt.format(t.tokensOut)} out`,
  ].filter((p): p is string => p !== null);
  return parts.length === 0 ? null : parts.join(" · ");
}

/** Line of an item: it starts at the dot when it is the first one and ends there when it is the last. */
function lineOf(first: boolean, last: boolean): string {
  return [
    "relative pl-7 before:absolute before:left-[5px] before:w-px before:bg-border before:content-['']",
    first ? "before:top-3.5" : "before:top-0",
    last ? "before:bottom-[calc(100%-0.875rem)]" : "before:bottom-0",
  ].join(" ");
}

/**
 * The rows. The gap is the time from the end of the previous turn of the window to this start,
 * so it needs that turn's `endedAt`; the first visible row has none, even when earlier turns are
 * hidden, because their data is not loaded.
 */
const rows = computed<Row[]>(() =>
  props.turns.map((t, i) => {
    const tone = tabTone(t.omissionsByKind);
    return {
      turn: t,
      tone,
      issues: issuesOf(t),
      gap: gapOf(props.turns[i - 1]?.endedAt ?? null, t.startedAt),
      duration: formatSpan(t.startedAt, t.endedAt),
      tokens: tokensOf(t),
      current: t.id === props.currentId,
      line: lineOf(
        i === 0 && hiddenBefore.value === 0,
        i === props.turns.length - 1 && hiddenAfter.value === 0,
      ),
    };
  }),
);
/** Rows up to the open one (all of them when it is not in the window) and the rows after it. */
const headRows = computed(() =>
  index.value < 0 ? rows.value : rows.value.slice(0, index.value + 1),
);
const tailRows = computed(() =>
  index.value < 0 ? [] : rows.value.slice(index.value + 1),
);
const lineBelow = computed(
  () => tailRows.value.length > 0 || hiddenAfter.value > 0,
);

function gapOf(prevEnd: string | null, start: string | null): string | null {
  const span = formatSpan(prevEnd, start);
  return span === null ? null : `+${span}`;
}

/** Key to the turn it opens: previous or next. */
const TARGET: Record<
  string,
  (prev: string | null, next: string | null) => string | null
> = {
  ArrowLeft: (prev) => prev,
  k: (prev) => prev,
  ArrowRight: (_prev, next) => next,
  j: (_prev, next) => next,
};

/** Focus is inside a menu, dialog, list box, combo box or popover: its own keys win. */
function inOverlay(target: EventTarget | null): boolean {
  const sel =
    "[role=menu],[role=dialog],[role=listbox],[role=combobox],[data-reka-popper-content-wrapper]";
  const active = document.activeElement;
  return (
    (target instanceof Element && target.closest(sel) !== null) ||
    active?.closest(sel) != null ||
    active?.getAttribute("aria-expanded") === "true" ||
    document.querySelector("[data-reka-popper-content-wrapper]") !== null
  );
}

function typing(target: EventTarget | null): boolean {
  return (
    target instanceof HTMLElement &&
    (target.isContentEditable ||
      ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName))
  );
}

useEventListener(
  typeof window === "undefined" ? undefined : window,
  "keydown",
  (e: KeyboardEvent) => {
    if (e.defaultPrevented || e.altKey || e.ctrlKey || e.metaKey) return;
    if (typing(e.target) || inOverlay(e.target)) return;
    const to = TARGET[e.key]?.(props.prevRef, props.nextRef) ?? null;
    if (to === null) return;
    e.preventDefault();
    void router.push(props.turnTo(to));
  },
);
</script>

<template>
  <div v-if="threaded" class="flex flex-col gap-3" data-testid="turn-tabs">
    <nav aria-label="Turns" class="flex items-center justify-end gap-1">
      <template v-for="s in steps" :key="s.testid">
        <RouterLink
          v-if="s.ref !== null"
          :to="turnTo(s.ref)"
          class="inline-flex size-8 items-center justify-center rounded-md border border-border text-muted-foreground hover:text-foreground"
          :aria-label="s.label"
          :aria-keyshortcuts="s.keys"
          :title="s.title"
          :data-testid="s.testid"
        >
          <component :is="s.icon" class="size-4" aria-hidden="true" />
        </RouterLink>
        <span
          v-else
          class="inline-flex size-8 items-center justify-center rounded-md border border-border opacity-40"
          aria-hidden="true"
        >
          <component :is="s.icon" class="size-4" />
        </span>
      </template>
    </nav>
    <div>
      <ol aria-label="Turns of the conversation" class="flex flex-col">
        <li
          v-if="hiddenBefore > 0"
          :class="[
            lineOf(false, false),
            'pb-3 text-sm text-muted-foreground tabular-nums',
          ]"
          data-testid="turns-hidden-before"
        >
          {{ hiddenBefore }} earlier
        </li>
        <template v-for="r in headRows" :key="r.turn.id">
          <li :class="[r.line, r.current && !lineBelow ? '' : 'pb-3']">
            <TurnThreadRow :row="r" :to="turnTo(r.turn.ref)" />
          </li>
        </template>
      </ol>
      <div :class="[lineBelow ? lineOf(false, false) : 'pl-7', 'pb-3 pt-1']">
        <slot />
      </div>
      <ol
        v-if="lineBelow"
        aria-label="Later turns of the conversation"
        class="flex flex-col"
      >
        <li v-for="r in tailRows" :key="r.turn.id" :class="[r.line, 'pb-3']">
          <TurnThreadRow :row="r" :to="turnTo(r.turn.ref)" />
        </li>
        <li
          v-if="hiddenAfter > 0"
          :class="[
            lineOf(false, true),
            'text-sm text-muted-foreground tabular-nums',
          ]"
          data-testid="turns-hidden-after"
        >
          {{ hiddenAfter }} later
        </li>
      </ol>
    </div>
  </div>
  <div v-else><slot /></div>
</template>
