<script setup lang="ts">
/**
 * The turns of a conversation, one row each (see `TurnListRow`). `side` is the fixed right column,
 * `strip` a horizontal strip above the turn (tablet), `list` the full-width list a phone opens on.
 * Previous / next buttons and the keys ← → (also k j) move between turns, by the refs the server
 * gives for the open turn.
 */

import { computed } from "vue";
import { ChevronLeft, ChevronRight } from "@lucide/vue";
import { useEventListener } from "@vueuse/core";
import { useRouter, RouterLink, type RouteLocationRaw } from "vue-router";
import { ISSUE_LIST } from "@/lib/issues";
import { formatSpan } from "@/lib/format";
import { tabTone } from "@/lib/turn-summary";
import PanelHeader from "@/components/views/PanelHeader.vue";
import TurnListRow, { type TurnRow } from "@/components/views/TurnListRow.vue";
import { Button } from "@/components/ui/button";
import type { AnalyticsTurnSummary as TurnSummary } from "@/generated/api/types.gen";

const router = useRouter();
const props = defineProps<{
  turns: TurnSummary[];
  /** Ref of the open turn; null on a phone that shows the list only. */
  currentRef: string | null;
  /** Previous and next turn of the open turn, from the server: the list never decides them. */
  prevRef: string | null;
  nextRef: string | null;
  /** Turns of the conversation, for the header; `turns` may hold fewer until the rest is loaded. */
  turnCount: number;
  layout: "side" | "strip" | "list";
  hasMore: boolean;
  loadingMore: boolean;
  turnTo: (turnRef: string) => RouteLocationRaw;
}>();
defineEmits<{ more: [] }>();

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

/** `1,204 in · 86 out`; a null side is left out. */
function tokensOf(t: TurnSummary): string | null {
  const parts = [
    t.tokensIn === null ? null : `${fmt.format(t.tokensIn)} in`,
    t.tokensOut === null ? null : `${fmt.format(t.tokensOut)} out`,
  ].filter((p): p is string => p !== null);
  return parts.length === 0 ? null : parts.join(" · ");
}

/** `+2 min`: from the end of the previous turn to this start; null when either time is missing. */
function gapOf(prevEnd: string | null, start: string | null): string | null {
  const span = formatSpan(prevEnd, start);
  return span === null ? null : `+${span}`;
}

const rows = computed<TurnRow[]>(() =>
  props.turns.map((t, i) => ({
    turn: t,
    tone: tabTone(t.omissionsByKind),
    issues: issuesOf(t),
    hints: ISSUE_LIST.filter((i) => (t.omissionsByKind[i.kind] ?? 0) > 0),
    gap: gapOf(props.turns[i - 1]?.endedAt ?? null, t.startedAt),
    duration: formatSpan(t.startedAt, t.endedAt),
    tokens: tokensOf(t),
    cost: t.cost === null || t.cost.amount === null ? null : t.cost,
    current: t.ref === props.currentRef,
    to: props.turnTo(t.ref),
  })),
);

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
  <aside
    :class="[
      'flex min-w-0 flex-col bg-sidebar',
      layout === 'side'
        ? 'min-h-0 border-l border-border'
        : 'border-b border-border',
    ]"
    aria-label="Turns of the conversation"
    data-testid="turn-tabs"
    :data-layout="layout"
  >
    <PanelHeader title="Turns" :count="turnCount">
      <nav
        v-if="currentRef !== null"
        aria-label="Turns"
        class="flex items-center gap-1"
      >
        <template v-for="s in steps" :key="s.testid">
          <Button
            v-if="s.ref !== null"
            as-child
            variant="ghost"
            size="icon"
            class="size-6"
          >
            <RouterLink
              :to="turnTo(s.ref)"
              :aria-label="s.label"
              :aria-keyshortcuts="s.keys"
              :title="s.title"
              :data-testid="s.testid"
            >
              <component :is="s.icon" class="size-4" aria-hidden="true" />
            </RouterLink>
          </Button>
          <span
            v-else
            class="inline-flex size-6 items-center justify-center opacity-40"
            aria-hidden="true"
          >
            <component :is="s.icon" class="size-4" />
          </span>
        </template>
      </nav>
    </PanelHeader>
    <div
      :class="[
        layout === 'strip' ? 'flex overflow-x-auto' : 'flex flex-col',
        layout === 'side' ? 'min-h-0 flex-1 overflow-auto' : '',
      ]"
    >
      <TurnListRow
        v-for="r in rows"
        :key="r.turn.id"
        :row="r"
        :strip="layout === 'strip'"
      />
      <div v-if="hasMore" class="shrink-0 px-3.5 py-2">
        <Button
          variant="ghost"
          size="sm"
          :disabled="loadingMore"
          data-testid="turns-more"
          @click="$emit('more')"
          >{{ loadingMore ? "Loading" : "Load more turns" }}</Button
        >
      </div>
    </div>
  </aside>
</template>
