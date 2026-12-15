<script setup lang="ts">
/**
 * "Trace Explorer": a flight recorder of this browser session. Every turn and pipeline run the demo
 * chat produces is kept (newest first, in `sessionStorage` per project and environment) and shown
 * as a feed: the newest as a waterfall of its spans, older ones as one summary line to expand.
 * Entries read with the same queries as the detail pages; see `TraceEntry`.
 */
import { tryOnScopeDispose, useIntervalFn } from "@vueuse/core";
import { computed, ref, shallowRef, watch } from "vue";
import CountUp from "@/components/demo/CountUp.vue";
import SpanDetail from "@/components/demo/SpanDetail.vue";
import TraceEntry from "@/components/demo/TraceEntry.vue";
import { Button } from "@/components/ui/button";
import { plural } from "@/lib/format";
import {
  entryKey,
  loadSession,
  saveSession,
  sessionStorageKey,
  withTarget,
  type EntryStats,
  type LiveSelection,
  type LiveTarget,
  type SessionEntry,
} from "@/lib/live-trace";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  /** The turn or run the chat is producing now; each new one joins the session list. */
  target: LiveTarget | null;
  /** Poll the target once a second; false reads once and stops. */
  active: boolean;
  /** A trace the visitor picked in the chat: its entry opens, scrolls into view and flashes. */
  focus?: { traceId: string; seq: number } | null;
}>();

/** Clock of the entries (epoch ms), once a second: it ends the polling of an entry that stays open. */
const now = ref(Date.now());
useIntervalFn(() => (now.value = Date.now()), 1000);

const storageKey = computed(() =>
  sessionStorageKey(props.projectId, props.environmentId),
);
const entries = ref<SessionEntry[]>([]);
/** Keys of the entries open as a waterfall. */
const expanded = ref<ReadonlySet<string>>(new Set());
const stats = shallowRef<ReadonlyMap<string, EntryStats>>(new Map());
const details = shallowRef<ReadonlyMap<string, LiveSelection | null>>(
  new Map(),
);
/** The span picked in the waterfall of one entry. */
const picked = ref<{ key: string; id: string } | null>(null);

function persist(): void {
  saveSession(sessionStorage, storageKey.value, entries.value);
}

// The list of the session is read again when the project or environment changes.
watch(
  storageKey,
  (key) => {
    entries.value = loadSession(sessionStorage, key);
    expanded.value = new Set(
      entries.value[0] === undefined ? [] : [entryKey(entries.value[0])],
    );
    picked.value = null;
    stats.value = new Map();
    details.value = new Map();
  },
  { immediate: true },
);

// A new target joins the list on top and opens; the older entries stay open only if the user opened them.
watch(
  () => props.target,
  (target) => {
    if (target === null) return;
    const next = withTarget(entries.value, target, Date.now());
    if (next.length === entries.value.length && next[0] === entries.value[0])
      return;
    entries.value = next;
    const first = next[0];
    if (first !== undefined) expanded.value = new Set([entryKey(first)]);
    persist();
  },
  { immediate: true },
);

const currentKey = computed(() => {
  const target = props.target;
  if (target === null) return null;
  return entryKey({
    kind: target.kind,
    id: target.kind === "trace" ? target.traceId : target.runRef,
  });
});

/** How long a focused entry stays highlighted. */
const HIGHLIGHT_MS = 1500;
/** Key of the highlighted entry and a counter that changes on each focus (0 when none). */
const highlighted = ref<{ key: string; n: number } | null>(null);
let highlightTimer: ReturnType<typeof setTimeout> | undefined;
tryOnScopeDispose(() => clearTimeout(highlightTimer));

// An unknown trace id (not in this session) is ignored.
watch(
  () => props.focus,
  (focus) => {
    if (focus === null || focus === undefined) return;
    const found = entries.value.find(
      (e) => e.kind === "trace" && e.id === focus.traceId,
    );
    if (found === undefined) return;
    const key = entryKey(found);
    expanded.value = new Set(expanded.value).add(key);
    highlighted.value = { key, n: focus.seq };
    clearTimeout(highlightTimer);
    highlightTimer = setTimeout(() => (highlighted.value = null), HIGHLIGHT_MS);
  },
);

function clear(): void {
  entries.value = [];
  expanded.value = new Set();
  stats.value = new Map();
  details.value = new Map();
  picked.value = null;
  persist();
}

function toggle(key: string): void {
  const next = new Set(expanded.value);
  if (!next.delete(key)) next.add(key);
  expanded.value = next;
}
function onStats(key: string, value: EntryStats): void {
  stats.value = new Map(stats.value).set(key, value);
}
function onSelection(key: string, value: LiveSelection | null): void {
  details.value = new Map(details.value).set(key, value);
}
function onSelect(key: string, id: string | null): void {
  picked.value = id === null ? null : { key, id };
}

const totals = computed(() => {
  let turns = 0;
  let spans = 0;
  let tokens = 0;
  let tools = 0;
  let chunks = 0;
  let receiving = false;
  for (const entry of entries.value) {
    if (entry.kind === "trace") turns += 1;
    const s = stats.value.get(entryKey(entry));
    if (s === undefined) continue;
    spans += s.spans;
    tokens += s.tokens;
    tools += s.tools;
    chunks += s.chunks;
    receiving ||= s.receiving;
  }
  return { turns, spans, tokens, tools, chunks, receiving };
});
const counters = computed(() => [
  { id: "turns", label: "turns", value: totals.value.turns },
  { id: "spans", label: "spans", value: totals.value.spans },
  { id: "tokens", label: "tokens", value: totals.value.tokens },
  { id: "tools", label: "tool calls", value: totals.value.tools },
  { id: "chunks", label: "chunks", value: totals.value.chunks },
]);

/** Announced to screen readers when the recording ends, not on every span. */
const finished = ref("");
watch(
  () => totals.value.receiving,
  (now, was) => {
    if (was && !now)
      finished.value = `Recording finished: ${plural(totals.value.spans, "span")}`;
  },
);

const selected = computed(() =>
  picked.value === null ? null : (details.value.get(picked.value.key) ?? null),
);
</script>

<template>
  <section class="flex min-h-0 flex-col bg-card" data-testid="live-trace-panel">
    <header class="flex flex-col gap-2 border-b border-border px-4 py-3">
      <div class="flex items-center justify-between gap-2">
        <h2 class="text-sm font-semibold">Trace Explorer</h2>
        <div class="flex items-center gap-2">
          <span
            v-if="totals.receiving"
            class="flex items-center gap-1.5 font-mono text-[11px] font-medium tracking-wider text-destructive"
            data-testid="live-trace-live"
          >
            <span
              class="size-2 animate-pulse rounded-full bg-destructive motion-reduce:animate-none"
            />REC
          </span>
          <Button
            v-if="entries.length > 0"
            variant="ghost"
            size="sm"
            class="h-6 px-2 text-xs"
            data-testid="trace-explorer-clear"
            @click="clear()"
            >Clear</Button
          >
        </div>
      </div>
      <dl
        class="grid grid-cols-5 gap-1"
        aria-label="Session totals"
        data-testid="trace-explorer-counters"
      >
        <div
          v-for="counter in counters"
          :key="counter.id"
          class="flex flex-col-reverse rounded-md bg-muted/60 px-2 py-1"
        >
          <dd
            class="font-mono text-sm leading-5 font-medium"
            :data-testid="`trace-explorer-counter-${counter.id}`"
          >
            <CountUp :value="counter.value" />
          </dd>
          <dt class="truncate text-[10px] text-muted-foreground">
            {{ counter.label }}
          </dt>
        </div>
      </dl>
      <p
        class="font-mono text-[11px] text-muted-foreground"
        data-testid="live-trace-subline"
      >
        {{
          entries.length === 0
            ? "waiting for a message"
            : `this session · ${plural(entries.length, "entry", "entries")}${active ? " · polling every 1 s" : ""}`
        }}
      </p>
    </header>

    <ol
      v-if="entries.length > 0"
      class="min-h-0 flex-1 overflow-y-auto"
      data-testid="trace-explorer-feed"
    >
      <TraceEntry
        v-for="entry in entries"
        :key="entryKey(entry)"
        :project-id="projectId"
        :environment-id="environmentId"
        :entry="entry"
        :is-current="entryKey(entry) === currentKey"
        :active="active"
        :now="now"
        :expanded="expanded.has(entryKey(entry))"
        :highlight="highlighted?.key === entryKey(entry) ? highlighted.n : 0"
        :selected-id="picked?.key === entryKey(entry) ? picked.id : null"
        @toggle="toggle(entryKey(entry))"
        @select="onSelect(entryKey(entry), $event)"
        @stats="onStats"
        @selection="onSelection"
      />
    </ol>
    <div
      v-else
      class="flex flex-1 flex-col items-center justify-center gap-4 px-6 py-8 text-center"
      data-testid="live-trace-empty"
    >
      <div class="flex w-48 flex-col gap-1.5 opacity-60" aria-hidden="true">
        <div
          v-for="(bar, i) in [
            [0, 100],
            [8, 55],
            [14, 30],
            [46, 38],
            [62, 30],
          ]"
          :key="i"
          class="h-2 rounded-sm bg-muted"
          :style="{
            marginLeft: `${bar[0]}%`,
            width: `${bar[1] - bar[0] / 2}%`,
          }"
        />
      </div>
      <div class="flex flex-col gap-1">
        <p class="text-sm font-medium">Nothing recorded yet</p>
        <p class="max-w-64 text-xs text-muted-foreground">
          Send a message to the agent. Each turn and each document pipeline
          lands here as a waterfall of its spans, as soon as the core stores
          them.
        </p>
      </div>
    </div>

    <div
      v-if="entries.length > 0"
      class="max-h-[45%] shrink-0 overflow-y-auto border-t border-border px-4 py-3"
      data-testid="live-trace-detail"
    >
      <template v-if="selected">
        <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1">
          <template v-for="[label, value] in selected.row.facts" :key="label">
            <dt class="text-xs text-muted-foreground">{{ label }}</dt>
            <dd class="font-mono text-xs break-all">{{ value }}</dd>
          </template>
        </dl>
        <SpanDetail
          v-if="selected.kind === 'trace'"
          :key="selected.row.id"
          :environment-id="environmentId"
          :row="selected.row"
          :turn-ref="selected.turnRef"
          :is-turn-root="selected.isTurnRoot"
        />
        <p
          v-else
          class="mt-2 text-xs text-muted-foreground"
          data-testid="live-trace-detail-note"
        >
          Model, tokens and tool details are per trace, so they are not shown
          for pipeline steps.
        </p>
      </template>
      <p v-else class="text-xs text-muted-foreground">
        Select a span to see its details.
      </p>
    </div>
    <footer
      v-if="entries.length > 0"
      class="border-t border-border px-4 py-2 text-xs text-muted-foreground"
    >
      <span data-testid="live-trace-count">{{
        `${plural(totals.spans, "span")} recorded this session`
      }}</span>
      <span class="sr-only" aria-live="polite">{{ finished }}</span>
    </footer>
  </section>
</template>
