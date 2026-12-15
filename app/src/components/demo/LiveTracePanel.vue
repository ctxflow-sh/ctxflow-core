<script setup lang="ts">
/**
 * "Recorded by ctxflow": the spans of the trace (or the steps of the pipeline run) the demo chat is
 * producing, read with the same queries as the detail pages, once a second while `active`.
 */
import { useQuery } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import { RouterLink } from "vue-router";
import SpanDetail from "@/components/demo/SpanDetail.vue";
import { Badge } from "@/components/ui/badge";
import {
  pipelineRows,
  traceRows,
  type LiveRow,
  type LiveSpanKind,
  type LiveTarget,
} from "@/lib/live-trace";
import { environmentPath } from "@/lib/nav";
import { orpc } from "@/lib/orpc";
import { traceRefOf } from "@/lib/trace-ref";
import { plural } from "@/lib/format";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  target: LiveTarget | null;
  /** Poll once a second; false reads once and stops. */
  active: boolean;
}>();

const POLL_MS = 1000;

const KIND_CLASS: Record<LiveSpanKind, string> = {
  agent: "bg-primary/15 text-primary",
  tool: "bg-warning/15 text-warning",
  retrieval: "bg-success/15 text-success",
  llm: "bg-accent text-accent-foreground",
  span: "bg-muted text-muted-foreground",
};

/** Hashed ref of the followed trace (the id in its URL); null for a pipeline or while it is computed. */
const traceRef = ref<string | null>(null);
watch(
  () => props.target,
  async (target) => {
    traceRef.value = null;
    if (target?.kind !== "trace") return;
    const ref_ = await traceRefOf(props.environmentId, target.traceId);
    if (props.target === target) traceRef.value = ref_;
  },
  { immediate: true },
);

/** The row whose facts show at the bottom; null shows the hint. */
const selectedId = ref<string | null>(null);
watch(
  () => props.target,
  () => (selectedId.value = null),
);
const selected = computed(
  () => rows.value.find((r) => r.id === selectedId.value) ?? null,
);

/** The turn a selected span belongs to: the span itself or its nearest ancestor that roots a turn. */
const selectedTurn = computed<{ ref: string | null; root: boolean }>(() => {
  const data = traceQuery.data.value;
  if (data === undefined || selected.value === null)
    return { ref: null, root: false };
  const byRef = new Map(data.links.turns.map((t) => [t.spanRef, t.ref]));
  const parents = new Map(data.spans.map((s) => [s.spanId, s]));
  let node = parents.get(selected.value.id);
  const start = node;
  const visited = new Set<string>();
  while (node !== undefined && !visited.has(node.spanId)) {
    visited.add(node.spanId);
    const ref = byRef.get(node.spanRef);
    if (ref !== undefined) return { ref, root: node === start };
    node =
      node.parentSpanId === null ? undefined : parents.get(node.parentSpanId);
  }
  return { ref: null, root: false };
});

const refetchInterval = computed(() => (props.active ? POLL_MS : false));

// The trace or run may not be stored yet: a 404 is "nothing yet", so no retries and the poll goes on.
const traceQuery = useQuery(
  computed(() => ({
    ...orpc.envActivity.traces.get.queryOptions({
      input: {
        environmentId: props.environmentId,
        traceRef: traceRef.value ?? "",
      },
    }),
    enabled: traceRef.value !== null,
    retry: false,
    refetchInterval: refetchInterval.value,
  })),
);
const runQuery = useQuery(
  computed(() => ({
    ...orpc.envActivity.pipelines.get.queryOptions({
      input: {
        environmentId: props.environmentId,
        runRef: props.target?.kind === "pipeline" ? props.target.runRef : "",
      },
    }),
    enabled: props.target?.kind === "pipeline",
    retry: false,
    refetchInterval: refetchInterval.value,
  })),
);

const rows = computed<LiveRow[]>(() => {
  if (props.target?.kind === "trace" && traceQuery.data.value !== undefined)
    return traceRows(traceQuery.data.value.spans);
  if (props.target?.kind === "pipeline" && runQuery.data.value !== undefined)
    return pipelineRows(runQuery.data.value.steps);
  return [];
});

const subline = computed(() => {
  const target = props.target;
  if (target === null) return "waiting for a message";
  const id =
    target.kind === "trace"
      ? `trace ${target.traceId.slice(0, 8)}`
      : `pipeline run ${target.runRef.slice(0, 12)}`;
  return props.active ? `${id} · polling every 1 s` : id;
});

const openLink = computed(() => {
  const target = props.target;
  if (target === null) return null;
  if (target.kind === "pipeline")
    return {
      label: "Open pipeline run →",
      to: environmentPath(
        props.projectId,
        props.environmentId,
        `pipelines/${encodeURIComponent(target.runRef)}`,
      ),
    };
  return traceRef.value === null
    ? null
    : {
        label: "Open trace →",
        to: environmentPath(
          props.projectId,
          props.environmentId,
          `traces/${traceRef.value}`,
        ),
      };
});
</script>

<template>
  <section
    class="flex min-h-0 flex-col rounded-xl border border-border bg-card"
    data-testid="live-trace-panel"
  >
    <header class="flex flex-col gap-0.5 border-b border-border px-4 py-3">
      <div class="flex items-center justify-between gap-2">
        <h2 class="text-sm font-semibold">Recorded by ctxflow</h2>
        <Badge
          v-if="active"
          variant="outline"
          class="gap-1.5 font-mono text-[11px]"
          data-testid="live-trace-live"
        >
          <span
            class="size-1.5 animate-pulse rounded-full bg-success motion-reduce:animate-none"
          />live
        </Badge>
      </div>
      <p
        class="font-mono text-xs text-muted-foreground"
        data-testid="live-trace-subline"
      >
        {{ subline }}
      </p>
    </header>
    <ol
      v-if="rows.length > 0"
      class="flex min-h-0 flex-1 flex-col overflow-y-auto py-1"
      data-testid="live-trace-spans"
    >
      <li v-for="row in rows" :key="row.id">
        <button
          type="button"
          class="flex w-full flex-col gap-0.5 py-1.5 pr-4 text-left hover:bg-accent/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
          :class="row.id === selectedId ? 'bg-accent' : ''"
          :style="{ paddingLeft: `${16 + row.depth * 16}px` }"
          :aria-pressed="row.id === selectedId"
          :data-testid="`live-trace-span-${row.id}`"
          @click="selectedId = row.id === selectedId ? null : row.id"
        >
          <span class="flex items-center gap-2">
            <span
              class="rounded px-1.5 font-mono text-[10px] leading-4 uppercase"
              :class="KIND_CLASS[row.kind]"
              >{{ row.kind }}</span
            >
            <span
              class="min-w-0 flex-1 font-mono text-[13px] break-words"
              :class="row.failed ? 'text-destructive' : ''"
              >{{ row.name }}</span
            >
            <span class="shrink-0 font-mono text-xs text-muted-foreground">{{
              row.duration ?? "…"
            }}</span>
          </span>
          <span
            v-if="row.detail"
            class="font-mono text-[11px] break-words text-muted-foreground"
          >
            {{ row.detail }}
          </span>
        </button>
      </li>
    </ol>
    <p
      v-else
      class="px-4 py-8 text-center text-sm text-muted-foreground"
      data-testid="live-trace-empty"
    >
      Each span shows up here as soon as the core stores it.
    </p>
    <div
      v-if="rows.length > 0"
      class="max-h-[40%] shrink-0 overflow-y-auto border-t border-border px-4 py-3"
      data-testid="live-trace-detail"
    >
      <template v-if="selected">
        <dl class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1">
          <template v-for="[label, value] in selected.facts" :key="label">
            <dt class="text-xs text-muted-foreground">{{ label }}</dt>
            <dd class="font-mono text-xs break-all">{{ value }}</dd>
          </template>
        </dl>
        <SpanDetail
          v-if="target?.kind === 'trace'"
          :key="selected.id"
          :environment-id="environmentId"
          :row="selected"
          :turn-ref="selectedTurn.ref"
          :is-turn-root="selectedTurn.root"
        />
        <p
          v-if="target?.kind === 'pipeline'"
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
      class="flex items-center justify-between border-t border-border px-4 py-2.5 text-xs text-muted-foreground"
    >
      <span aria-live="polite" data-testid="live-trace-count">{{
        `${plural(rows.length, "span")} stored`
      }}</span>
      <RouterLink
        v-if="openLink"
        :to="openLink.to"
        class="text-primary hover:underline"
        data-testid="live-trace-open"
        >{{ openLink.label }}</RouterLink
      >
    </footer>
  </section>
</template>
