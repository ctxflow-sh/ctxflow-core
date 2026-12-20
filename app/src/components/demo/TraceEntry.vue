<script setup lang="ts">
/**
 * One entry of the Trace Explorer feed: a turn or a pipeline run of this session. Collapsed it is
 * one summary line; expanded it shows the waterfall. It reads with the same queries as the detail
 * pages: it polls once a second only while it is the followed target or still receiving spans, and
 * a finished entry is read once (vue-query keeps it).
 */
import { useQuery } from "@tanstack/vue-query";
import { useIntersectionObserver } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import TraceWaterfall from "@/components/demo/TraceWaterfall.vue";
import { Button } from "@/components/ui/button";
import {
  entryKey,
  pipelineRows,
  traceRows,
  waterfallExtent,
  type EntryStats,
  type LiveRow,
  type LiveSelection,
  type SessionEntry,
} from "@/lib/live-trace";
import { formatMs, MS_LIVE, plural } from "@/lib/format";
import { environmentPath } from "@/lib/nav";
import { traceTo } from "@/lib/trace-links";
import { traceRefOf } from "@/lib/trace-ref";
import {
  getPipelineRunOptions,
  getTraceOptions,
  getTurnOptions,
  getTurnTextOptions,
} from "@/generated/api/@tanstack/vue-query.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  entry: SessionEntry;
  /** The entry the chat is producing now. */
  isCurrent: boolean;
  /** The page is polling its followed target. */
  active: boolean;
  /** Clock of the panel (epoch ms), ticking once a second. */
  now: number;
  expanded: boolean;
  selectedId: string | null;
  /** Changes on each focus request from the chat while the entry is highlighted; 0 when it is not. */
  highlight?: number;
}>();
const emit = defineEmits<{
  toggle: [];
  select: [id: string | null];
  stats: [key: string, stats: EntryStats];
  selection: [key: string, selection: LiveSelection | null];
}>();

const POLL_MS = 1000;
/** How long after it started an entry that is not the followed one may still receive spans. */
const FRESH_MS = { trace: 120_000, pipeline: 60_000 } as const;
const STALE_MS = 60_000;
const PREVIEW = 90;

const key = computed(() => entryKey(props.entry));

// A focus request from the chat brings the entry into view (no animation if the user prefers none).
watch(
  () => props.highlight,
  (value) => {
    if (value === undefined || value === 0) return;
    const calm = window.matchMedia("(prefers-reduced-motion: reduce)").matches;
    root.value?.scrollIntoView({
      block: "nearest",
      behavior: calm ? "auto" : "smooth",
    });
  },
);

/** Reads wait until the summary line has been on screen once (or the entry is open or followed), so a long restored list does not fetch all at once. */
const root = ref<HTMLElement | null>(null);
const seen = ref(false);
useIntersectionObserver(root, ([first]) => {
  if (first?.isIntersecting === true) seen.value = true;
});
const wanted = computed(() => seen.value || props.expanded || props.isCurrent);
const isTrace = computed(() => props.entry.kind === "trace");

/** Hashed ref of the trace (the id in its URL); null for a pipeline or while it is computed. */
const traceRef = ref<string | null>(null);
watch(
  () => props.entry,
  async (entry) => {
    traceRef.value = null;
    if (entry.kind !== "trace") return;
    const ref_ = await traceRefOf(props.environmentId, entry.id);
    if (props.entry === entry) traceRef.value = ref_;
  },
  { immediate: true },
);

const fresh = computed(
  () => props.now - props.entry.startedAt < FRESH_MS[props.entry.kind],
);
const followed = computed(() => props.isCurrent && props.active);

// Poll while followed, or while it may still be receiving spans (nothing stored yet, or a span with no end).
// The trace or run may not be stored yet: a 404 is "nothing yet", so no retries and the poll goes on.
const traceQuery = useQuery(
  computed(() => {
    const followedNow = followed.value;
    const freshNow = fresh.value;
    return {
      ...getTraceOptions({
        path: {
          environmentId: props.environmentId,
          traceRef: traceRef.value ?? "",
        },
      }),
      enabled: wanted.value && isTrace.value && traceRef.value !== null,
      staleTime: STALE_MS,
      retry: false,
      refetchInterval: (query: {
        state: { data?: { spans: ReadonlyArray<{ endedAt: string | null }> } };
      }): number | false => {
        const data = query.state.data;
        return followedNow ||
          (freshNow &&
            (data === undefined || data.spans.some((s) => s.endedAt === null)))
          ? POLL_MS
          : false;
      },
    };
  }),
);
const runQuery = useQuery(
  computed(() => {
    const followedNow = followed.value;
    const freshNow = fresh.value;
    return {
      ...getPipelineRunOptions({
        path: {
          environmentId: props.environmentId,
          runRef: props.entry.kind === "pipeline" ? props.entry.id : "",
        },
      }),
      enabled: wanted.value && props.entry.kind === "pipeline",
      staleTime: STALE_MS,
      retry: false,
      refetchInterval: (query: {
        state: { data?: { open: boolean } };
      }): number | false => {
        const data = query.state.data;
        return followedNow || (freshNow && (data === undefined || data.open))
          ? POLL_MS
          : false;
      },
    };
  }),
);
const query = computed(() => (isTrace.value ? traceQuery : runQuery));

/** Ids of the tool calls that went through an MCP server, once the turn is read. */
const mcpCallIds = computed(
  () =>
    new Set(
      turn.value?.toolCalls
        .filter((c) => c.serverName !== null)
        .map((c) => c.id) ?? [],
    ),
);
const rows = computed<LiveRow[]>(() => {
  if (isTrace.value)
    return traceQuery.data.value === undefined
      ? []
      : traceRows(traceQuery.data.value.spans).map((r) =>
          mcpCallIds.value.has(r.id) ? { ...r, kind: "mcp" } : r,
        );
  return runQuery.data.value === undefined
    ? []
    : pipelineRows(runQuery.data.value.steps);
});
const open = computed(() => rows.value.some((r) => r.endMs === null));
/** The trace has a span with no end (from the raw spans: the rows depend on the turn this gates). */
const traceOpen = computed(
  () => traceQuery.data.value?.spans.some((s) => s.endedAt === null) ?? true,
);
/** Derived from stable state only: the error state of a query without data flips on every refetch. */
const receiving = computed(
  () =>
    followed.value || (fresh.value && (rows.value.length === 0 || open.value)),
);
const failed = computed(() => rows.value.some((r) => r.failed));
const hasData = computed(() => query.value.data.value !== undefined);
/**
 * The read failed and nothing was ever received. A query without data goes error -> pending ->
 * error on each refetch, so this latches: set by an error, cleared only by data. While the entry is
 * fresh (the core has not stored it yet: not found) it is "waiting", not an error.
 */
const errored = ref(false);
watch(
  [() => query.value.isError.value, hasData],
  ([isError, data]) => {
    if (data) errored.value = false;
    else if (isError) errored.value = true;
  },
  { immediate: true },
);
const showError = computed(
  () => errored.value && !hasData.value && !fresh.value,
);

/** The turn of the trace (its first turn link), read once the trace has no open span: tokens and tool calls. */
const turnRef = computed(
  () => traceQuery.data.value?.links.turns[0]?.ref ?? null,
);
const turnQuery = useQuery(
  computed(() => ({
    ...getTurnOptions({
      path: {
        environmentId: props.environmentId,
        turnRef: turnRef.value ?? "",
      },
    }),
    enabled: turnRef.value !== null && !traceOpen.value,
    retry: false,
    staleTime: STALE_MS,
  })),
);
const turn = computed(() => turnQuery.data.value ?? null);
/** The question: read only once the entry is opened, then kept by the cache. */
const textQuery = useQuery(
  computed(() => ({
    ...getTurnTextOptions({
      path: {
        environmentId: props.environmentId,
        turnRef: turnRef.value ?? "",
      },
    }),
    enabled: props.expanded && turnRef.value !== null && !traceOpen.value,
    retry: false,
    staleTime: STALE_MS,
  })),
);
const question = computed(() => {
  const text = textQuery.data.value?.prompt.text;
  if (text === undefined || text === null) return null;
  const line = text.replace(/\s+/g, " ").trim();
  return line.length > PREVIEW ? `${line.slice(0, PREVIEW)}…` : line;
});

const tokens = computed(() =>
  turn.value === null
    ? 0
    : (turn.value.tokensIn ?? 0) + (turn.value.tokensOut ?? 0),
);
const toolCount = computed(
  () =>
    turn.value?.toolCalls.length ??
    rows.value.filter((r) => r.kind === "tool" || r.kind === "mcp").length,
);
const usedMcp = computed(
  () =>
    turn.value?.toolCalls.some((c) => c.serverName !== null) ??
    rows.value.some((r) => r.kind === "mcp"),
);
const chunks = computed(
  () =>
    turn.value?.toolCalls.reduce((n, c) => n + c.contextItems.length, 0) ?? 0,
);

// The turn is read again when spans arrive after its first read.
watch(
  () => rows.value.length,
  () => {
    if (turn.value !== null && !traceOpen.value) void turnQuery.refetch();
  },
);

const stats = computed<EntryStats>(() => ({
  spans: rows.value.length,
  tools: toolCount.value,
  chunks: chunks.value,
  tokens: tokens.value,
  receiving: receiving.value,
}));
watch(stats, (value) => emit("stats", key.value, value), {
  immediate: true,
  deep: true,
});

const duration = computed(() => {
  const { total } = waterfallExtent(rows.value);
  return total === 0 ? null : formatMs(total, MS_LIVE);
});

const label = computed(() => {
  if (isTrace.value) return question.value ?? `Turn #${props.entry.seq}`;
  const run = runQuery.data.value;
  return `PIPELINE ${run?.name ?? props.entry.id.slice(0, 12)}`;
});

/** The turn a selected span belongs to: the span itself or its nearest ancestor that roots a turn. */
const selection = computed<LiveSelection | null>(() => {
  const row = rows.value.find((r) => r.id === props.selectedId);
  if (row === undefined) return null;
  let turnRefOf: string | null = null;
  let root = false;
  const data = traceQuery.data.value;
  if (isTrace.value && data !== undefined) {
    const byRef = new Map(data.links.turns.map((t) => [t.spanRef, t.ref]));
    const spans = new Map(data.spans.map((s) => [s.spanId, s]));
    let node = spans.get(row.id);
    const start = node;
    const visited = new Set<string>();
    while (node !== undefined && !visited.has(node.spanId)) {
      visited.add(node.spanId);
      const found = byRef.get(node.spanRef);
      if (found !== undefined) {
        turnRefOf = found;
        root = node === start;
        break;
      }
      node =
        node.parentSpanId === null ? undefined : spans.get(node.parentSpanId);
    }
  }
  return {
    kind: props.entry.kind,
    row,
    turnRef: turnRefOf,
    isTurnRoot: root,
  };
});
watch(selection, (value) => emit("selection", key.value, value), {
  immediate: true,
});

const openLink = computed(() => {
  if (!isTrace.value)
    return {
      label: "Open pipeline run →",
      to: environmentPath(
        props.projectId,
        props.environmentId,
        `pipelines/${encodeURIComponent(props.entry.id)}`,
      ),
    };
  return traceRef.value === null
    ? null
    : {
        label: "Open trace →",
        to: traceTo(
          (segment) =>
            environmentPath(props.projectId, props.environmentId, segment),
          traceRef.value,
        ),
      };
});

const bodyId = computed(
  () => `trace-explorer-body-${props.entry.seq}-${props.entry.kind}`,
);
</script>

<template>
  <li
    ref="root"
    class="border-b border-border transition-shadow duration-500 motion-reduce:transition-none"
    :class="
      highlight ? 'bg-primary/10 shadow-[inset_3px_0_0_var(--primary)]' : ''
    "
    :data-testid="`trace-explorer-entry-${entry.id}`"
  >
    <button
      type="button"
      class="flex w-full items-center gap-2 px-3 py-2 text-left hover:bg-accent/40 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none focus-visible:ring-inset"
      :class="expanded ? 'bg-accent/30' : ''"
      :aria-expanded="expanded"
      :aria-controls="bodyId"
      :data-testid="`trace-explorer-toggle-${entry.id}`"
      @click="emit('toggle')"
    >
      <span
        class="inline-block size-3 shrink-0 text-muted-foreground transition-transform motion-reduce:transition-none"
        :class="expanded ? 'rotate-90' : ''"
        aria-hidden="true"
        >▸</span
      >
      <span
        class="shrink-0 rounded bg-muted px-1.5 font-mono text-[10px] leading-4 text-muted-foreground"
        >{{ isTrace ? "#" : "↻" }}{{ entry.seq }}</span
      >
      <span
        class="min-w-0 flex-1 truncate text-sm"
        :class="
          isTrace && question === null ? 'font-mono text-muted-foreground' : ''
        "
        >{{ label }}</span
      >
      <span
        v-if="usedMcp"
        class="shrink-0 rounded bg-warning/15 px-1 font-mono text-[9px] leading-4 text-warning uppercase"
        title="Used tools through an MCP server"
        >mcp</span
      >
      <span
        v-if="tokens > 0"
        class="shrink-0 font-mono text-[11px] text-muted-foreground"
        >{{ tokens.toLocaleString("en-US") }} tok</span
      >
      <span
        class="shrink-0 font-mono text-[11px] text-muted-foreground tabular-nums"
        >{{ duration ?? "…" }}</span
      >
      <span
        class="size-2 shrink-0 rounded-full"
        :class="[
          receiving
            ? 'animate-pulse bg-primary motion-reduce:animate-none'
            : failed
              ? 'bg-destructive'
              : hasData
                ? 'bg-success'
                : 'bg-muted-foreground/40',
        ]"
        :title="
          receiving
            ? 'receiving'
            : failed
              ? 'error'
              : hasData
                ? 'ok'
                : 'waiting'
        "
        role="img"
        :aria-label="
          receiving
            ? 'receiving'
            : failed
              ? 'error'
              : hasData
                ? 'ok'
                : 'waiting'
        "
      />
    </button>
    <div v-if="expanded" :id="bodyId" class="pb-2">
      <div
        v-if="showError"
        class="flex items-center justify-between gap-2 px-3 py-3 text-xs text-muted-foreground"
        role="alert"
        :data-testid="`trace-explorer-error-${entry.id}`"
      >
        <span>Could not read the spans of this entry.</span>
        <Button variant="outline" size="sm" @click="query.refetch()"
          >Retry</Button
        >
      </div>
      <div
        v-else-if="rows.length === 0"
        class="flex flex-col gap-1.5 px-3 py-2"
        :data-testid="`trace-explorer-loading-${entry.id}`"
        role="status"
        aria-label="Waiting for spans"
      >
        <div
          v-for="(w, i) in [
            [0, 100],
            [6, 60],
            [14, 38],
            [14, 30],
            [52, 40],
          ]"
          :key="i"
          class="h-3.5 animate-pulse rounded-sm bg-muted motion-reduce:animate-none"
          :style="{ marginLeft: `${w[0]}%`, width: `${w[1] - w[0] / 2}%` }"
        />
      </div>
      <template v-else>
        <TraceWaterfall
          :entry-id="entry.id"
          :rows="rows"
          :selected-id="selectedId"
          @select="emit('select', $event)"
        />
        <div
          class="flex items-center justify-between px-3 pt-1.5 text-xs text-muted-foreground"
        >
          <span>{{ plural(rows.length, "span") }} stored</span>
          <RouterLink
            v-if="openLink"
            :to="openLink.to"
            class="text-primary hover:underline"
            :data-testid="`trace-explorer-open-${entry.id}`"
            >{{ openLink.label }}</RouterLink
          >
        </div>
      </template>
    </div>
  </li>
</template>
