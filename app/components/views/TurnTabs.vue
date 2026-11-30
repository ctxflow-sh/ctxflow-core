<script setup lang="ts">
/**
 * Turn tabs with a state dot (M3): red failed tool, amber stale or missing retrieval, no dot
 * when the turn is clean. Previous / next buttons and the keys
 * ← → (also k j) move between turns.
 */
import { ChevronLeft, ChevronRight } from "@lucide/vue";
import { useEventListener } from "@vueuse/core";
import type { RouteLocationRaw } from "vue-router";
import { ISSUE_LIST } from "@/lib/issues";
import { TONE_BAR } from "@/lib/state-tone";
import { tabTone } from "@/lib/turn-view";
import type { TurnSummary } from "#shared/agent-read";
import { turnLabel } from "#shared/display-name";

const props = defineProps<{
  /** A window of turns around the open one, for the tabs; empty when it could not be loaded. */
  turns: TurnSummary[];
  currentId: number;
  /** Previous and next turn, from the server: the tabs never decide them. */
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
/** Turns of the conversation outside the window, on each side (tabs show only a window). */
const hiddenBefore = computed(() =>
  index.value < 0 ? 0 : props.position - 1 - index.value,
);
const hiddenAfter = computed(() =>
  index.value < 0
    ? 0
    : props.turnCount - props.position - (props.turns.length - 1 - index.value),
);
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

/** Names of the issues of a tab, for its accessible label and tooltip; "Not measured" is not "No issues". */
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
    aria-label="Turns"
    class="flex items-center gap-2"
    data-testid="turn-tabs"
  >
    <ul class="flex flex-1 flex-wrap items-center gap-1.5">
      <li
        v-if="hiddenBefore > 0"
        class="text-sm text-muted-foreground tabular-nums"
        data-testid="turns-hidden-before"
      >
        {{ hiddenBefore }} earlier
      </li>
      <li v-for="t in turns" :key="t.id">
        <NuxtLink
          :to="turnTo(t.ref)"
          :class="[
            'inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-sm tabular-nums',
            t.id === currentId
              ? 'border-primary bg-accent text-accent-foreground'
              : 'border-border text-muted-foreground hover:text-foreground',
          ]"
          :aria-current="t.id === currentId ? 'step' : undefined"
          :title="issuesOf(t)"
          :data-testid="`turn-tab-${t.ref}`"
          :data-tone="tabTone(t.omissionsByKind) ?? 'none'"
        >
          <span
            v-if="tabTone(t.omissionsByKind)"
            :class="[
              'size-2 rounded-full',
              TONE_BAR[tabTone(t.omissionsByKind) ?? 'neutral'],
            ]"
            aria-hidden="true"
          />
          {{ turnLabel(t.seq) }}
          <span class="sr-only">: {{ issuesOf(t) }}</span>
        </NuxtLink>
      </li>
      <li
        v-if="hiddenAfter > 0"
        class="text-sm text-muted-foreground tabular-nums"
        data-testid="turns-hidden-after"
      >
        {{ hiddenAfter }} later
      </li>
    </ul>
    <div class="flex gap-1">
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
  </nav>
</template>
