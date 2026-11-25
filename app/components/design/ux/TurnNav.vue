<script setup lang="ts">
/**
 * Turn tabs with a state dot (M3): red failed tool, amber stale or missing retrieval, grey
 * unused context only, no dot when the turn is clean. Previous / next buttons and the keys
 * ← → (also k j) move between turns.
 */
import { ChevronLeft, ChevronRight } from "@lucide/vue";
import { useEventListener } from "@vueuse/core";
import type { RouteLocationRaw } from "vue-router";
import { ISSUES, TONE_BAR, type IssueSpec } from "@/design/ux-p1";
import { tabTone } from "@/design/ux-turn";
import type { TurnTab } from "@/design/ux-p2";

const props = defineProps<{
  tabs: TurnTab[];
  currentId: number;
  turnTo: (tab: TurnTab) => RouteLocationRaw;
}>();

const index = computed(() =>
  props.tabs.findIndex((t) => t.id === props.currentId),
);
const prev = computed(() => props.tabs[index.value - 1] ?? null);
const next = computed(() => props.tabs[index.value + 1] ?? null);
const steps = computed(() => [
  {
    tab: prev.value,
    icon: ChevronLeft,
    label: "Previous turn",
    keys: "ArrowLeft",
    title: "Previous turn (←)",
    testid: "turn-prev",
  },
  {
    tab: next.value,
    icon: ChevronRight,
    label: "Next turn",
    keys: "ArrowRight",
    title: "Next turn (→)",
    testid: "turn-next",
  },
]);

/** Names of the issues of a tab, for its accessible label and tooltip. */
function issuesOf(tab: TurnTab): string {
  const names = Object.values(ISSUES)
    .filter((i: IssueSpec) => (tab.omissionsByKind[i.kind] ?? 0) > 0)
    .map((i) => i.label);
  return names.length === 0 ? "No issues" : names.join(", ");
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
    if (e.altKey || e.ctrlKey || e.metaKey || typing(e.target)) return;
    const to =
      e.key === "ArrowLeft" || e.key === "k"
        ? prev.value
        : e.key === "ArrowRight" || e.key === "j"
          ? next.value
          : null;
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
    <ul class="flex flex-1 flex-wrap gap-1.5">
      <li v-for="t in tabs" :key="t.id">
        <NuxtLink
          :to="turnTo(t)"
          :class="[
            'inline-flex items-center gap-1.5 rounded-md border px-2.5 py-1 text-sm tabular-nums',
            t.id === currentId
              ? 'border-primary bg-accent text-accent-foreground'
              : 'border-border text-muted-foreground hover:text-foreground',
          ]"
          :aria-current="t.id === currentId ? 'page' : undefined"
          :title="issuesOf(t)"
          :data-testid="`turn-tab-${t.id}`"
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
          Turn {{ t.seq ?? t.id }}
          <span class="sr-only">: {{ issuesOf(t) }}</span>
        </NuxtLink>
      </li>
    </ul>
    <div class="flex gap-1">
      <template v-for="s in steps" :key="s.testid">
        <NuxtLink
          v-if="s.tab"
          :to="turnTo(s.tab)"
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
