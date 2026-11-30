<script setup lang="ts">
/**
 * The turns of a conversation as one vertical thread. Each turn is a row with a state dot (red
 * failed tool, amber stale or missing retrieval, hollow when clean), its label, start time, gap
 * since the previous turn, duration, tokens and model. The open turn is the highlighted row and
 * its detail (the default slot) renders directly under it; the other rows link to their turn.
 * Without a conversation of several turns only the slot renders. Previous / next buttons and the
 * keys ← → (also k j) move between turns.
 */
import { ChevronLeft, ChevronRight } from "@lucide/vue";
import { useEventListener } from "@vueuse/core";
import type { RouteLocationRaw } from "vue-router";
import { ISSUE_LIST } from "@/lib/issues";
import { TONE_BAR } from "@/lib/state-tone";
import { formatClock, formatDuration } from "@/lib/format";
import { tabTone } from "@/lib/turn-view";
import type { TurnSummary } from "#shared/agent-read";
import { turnLabel } from "#shared/display-name";

const props = defineProps<{
  /** A window of turns around the open one, for the rows; empty when it could not be loaded. */
  turns: TurnSummary[];
  currentId: number;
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
function issuesOf(tab: TurnSummary): string {
  const names = ISSUE_LIST.filter(
    (i) => (tab.omissionsByKind[i.kind] ?? 0) > 0,
  ).map((i) => i.label);
  const kinds = Object.values(tab.omissionsByKind);
  const partial = kinds.some((n) => n === null);
  if (names.length > 0) {
    return partial
      ? `${names.join(", ")}; some kinds not measured`
      : names.join(", ");
  }
  if (kinds.every((n) => n === null)) return "Issues not measured here";
  return partial ? "No issues found; some kinds not measured" : "No issues";
}

/** Time from the end of the previous turn (or its start when it has no end) to this start. */
function gapOf(i: number): string | null {
  const prev = props.turns[i - 1];
  const start = props.turns[i]?.startedAt ?? null;
  const from = prev === undefined ? null : (prev.endedAt ?? prev.startedAt);
  if (from === null || start === null) return null;
  if (new Date(start).getTime() < new Date(from).getTime()) return null;
  return `+${formatDuration(from, start) ?? ""}`;
}

/** `1,204 in · 86 out`; a null side is left out. */
function tokensOf(t: TurnSummary): string | null {
  const parts = [
    t.tokensIn === null ? null : `${fmt.format(t.tokensIn)} in`,
    t.tokensOut === null ? null : `${fmt.format(t.tokensOut)} out`,
  ].filter((p): p is string => p !== null);
  return parts.length === 0 ? null : parts.join(" · ");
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
    void navigateTo(props.turnTo(to));
  },
);
</script>

<template>
  <nav
    v-if="threaded"
    aria-label="Turns"
    class="flex flex-col gap-3"
    data-testid="turn-tabs"
  >
    <div class="flex items-center justify-end gap-1">
      <template v-for="s in steps" :key="s.testid">
        <NuxtLink
          v-if="s.ref !== null"
          :to="turnTo(s.ref)"
          class="inline-flex size-8 items-center justify-center rounded-md border border-border text-muted-foreground hover:text-foreground"
          :aria-label="s.label"
          :aria-keyshortcuts="s.keys"
          :title="s.title"
          :data-testid="s.testid"
        >
          <component :is="s.icon" class="size-4" aria-hidden="true" />
        </NuxtLink>
        <span
          v-else
          class="inline-flex size-8 items-center justify-center rounded-md border border-border opacity-40"
          aria-hidden="true"
        >
          <component :is="s.icon" class="size-4" />
        </span>
      </template>
    </div>
    <ol class="flex flex-col">
      <li
        v-if="hiddenBefore > 0"
        class="relative pb-3 pl-7 text-sm text-muted-foreground tabular-nums before:absolute before:bottom-0 before:left-[5px] before:top-0 before:w-px before:bg-border"
        data-testid="turns-hidden-before"
      >
        {{ hiddenBefore }} earlier
      </li>
      <li
        v-for="(t, i) in turns"
        :key="t.id"
        class="relative pb-3 pl-7 before:absolute before:left-[5px] before:w-px before:bg-border before:content-[''] last:pb-0"
        :class="[
          i === 0 && hiddenBefore === 0 ? 'before:top-3.5' : 'before:top-0',
          i === turns.length - 1 && hiddenAfter === 0
            ? 'before:h-3.5'
            : 'before:bottom-0',
        ]"
      >
        <span
          :class="[
            'absolute left-0 top-2.5 size-[11px] rounded-full border',
            tabTone(t.omissionsByKind)
              ? [
                  'border-transparent',
                  TONE_BAR[tabTone(t.omissionsByKind) ?? 'neutral'],
                ]
              : 'border-muted-foreground/60 bg-background',
            t.id === currentId
              ? 'ring-2 ring-primary ring-offset-2 ring-offset-background'
              : '',
          ]"
          aria-hidden="true"
        />
        <NuxtLink
          :to="turnTo(t.ref)"
          :class="[
            'flex flex-wrap items-baseline gap-x-3 gap-y-0.5 rounded-md border px-3 py-1.5 text-sm tabular-nums',
            t.id === currentId
              ? 'border-primary bg-accent text-accent-foreground'
              : 'border-transparent text-muted-foreground hover:border-border hover:text-foreground',
          ]"
          :aria-current="t.id === currentId ? 'step' : undefined"
          :title="issuesOf(t)"
          :data-testid="`turn-tab-${t.ref}`"
          :data-tone="tabTone(t.omissionsByKind) ?? 'none'"
        >
          <span class="font-medium">{{ turnLabel(t.seq) }}</span>
          <span v-if="t.startedAt !== null">{{
            formatClock(t.startedAt)
          }}</span>
          <span v-if="gapOf(i) !== null" class="text-muted-foreground">{{
            gapOf(i)
          }}</span>
          <span
            v-if="formatDuration(t.startedAt, t.endedAt) !== null"
            class="hidden sm:inline"
            >{{ formatDuration(t.startedAt, t.endedAt) }}</span
          >
          <span v-if="tokensOf(t) !== null" class="hidden sm:inline">{{
            tokensOf(t)
          }}</span>
          <span
            v-if="t.model"
            class="hidden text-muted-foreground/80 md:inline"
            >{{ t.model }}</span
          >
          <span class="sr-only">: {{ issuesOf(t) }}</span>
        </NuxtLink>
        <div v-if="t.id === currentId" class="mt-4 mb-3">
          <slot />
        </div>
      </li>
      <li
        v-if="hiddenAfter > 0"
        class="relative pl-7 text-sm text-muted-foreground tabular-nums before:absolute before:left-[5px] before:top-0 before:h-3.5 before:w-px before:bg-border"
        data-testid="turns-hidden-after"
      >
        {{ hiddenAfter }} later
      </li>
    </ol>
    <!-- The window could not be loaded: the open turn still shows. -->
    <div v-if="index < 0"><slot /></div>
  </nav>
  <div v-else><slot /></div>
</template>
