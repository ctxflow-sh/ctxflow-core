<script setup lang="ts">
/**
 * The lineage of the context of a turn as a graph: Source → Version served → Chunk →
 * Retrieval → Answer. It lives in the Lineage tab of the turn panel; the chunk list of the turn
 * body is its text equivalent. The picked item (`selected`, an `item_ref`) lights its path and dims
 * the rest, as the step graph of a run does. Nodes
 * are HTML boxes over an SVG of edges, so they keep native focus, names and truncation. A stale
 * node differs by its icon, its tint and its word, not only by colour; red is for a failed call
 * only. It is on the same canvas as the step graph: dotted background, zoom
 * buttons, minimap, drag to pan, nodes that can be moved. The page scrolls with the plain wheel; the
 * zoom is ctrl/cmd + wheel or pinch. The entrance animation runs once on mount and not at all with
 * `prefers-reduced-motion: reduce`.
 */

import { useLineagePlayed } from "@/composables/useLineagePlayed";
import { ref, computed, onMounted, onBeforeUnmount } from "vue";
import {
  CircleCheck,
  CircleHelp,
  CircleMinus,
  CircleX,
  Database,
  FileClock,
  Split,
  Trash2,
} from "@lucide/vue";
import { useMediaQuery, useMounted } from "@vueuse/core";
import type { Component } from "vue";
import type { AnalyticsTurnDetailBody as TurnDetail } from "@/generated/api/types.gen";
import LazyFlowCanvas from "@/components/views/LazyFlowCanvas.vue";
import GraphLegend from "@/components/views/GraphLegend.vue";
import GraphNodeCard from "@/components/views/GraphNodeCard.vue";
import PlainUnavailable from "@/components/views/PlainUnavailable.vue";
import type { MissingSignal } from "@/components/views/UnavailableBanner.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { useMovedLayout } from "@/composables/useMovedLayout";
import { CANVAS_INSETS } from "@/lib/graph-canvas";
import { moveNodes } from "@/lib/graph-layout";
import {
  buildLineageGraph,
  COLUMN_PITCH,
  layoutGraph,
  lineagePath,
  nodeOf,
  type GraphEdge,
  type GraphNode,
  type NodeState,
} from "@/lib/lineage-graph";
import {
  EDGE_LABEL_ATTENTION,
  EDGE_STROKE,
  NODE_LOOK,
  type LegendItem,
  type NodeLook,
} from "@/lib/graph-style";
import type { StateTone } from "@/lib/state-tone";
import { RETRIEVAL_NOT_MEASURED, type CallRow } from "@/lib/turn-view";

const props = defineProps<{
  turn: TurnDetail;
  calls: CallRow[];
  /** Anchor of the chunk list, for "+N more". */
  listHref: string;
  /** The `item_ref` of the picked item: its path is lit and the rest dimmed. */
  selected?: string | null;
  /** Signals the retrieval needs and are not measured: the empty state says so. */
  missingRetrieval?: MissingSignal[];
}>();
const emit = defineEmits<{ pick: [ref: string]; clear: [] }>();

/**
 * Phone width (Tailwind `sm`): the graph turns vertical and groups the chunks by document. It
 * only counts once mounted, so the first client render equals the server render.
 */
const mounted = useMounted();
const phoneQuery = useMediaQuery("(max-width: 639px)");
const phone = computed(() => mounted.value && phoneQuery.value);
const expanded = ref<ReadonlySet<string>>(new Set());
const graph = computed(() =>
  buildLineageGraph(props.turn, props.calls, {
    compact: phone.value,
    expanded: expanded.value,
  }),
);

const orientation = computed(() => (phone.value ? "vertical" : "horizontal"));
const canvas = ref<{ focusNode: (id: string) => Promise<void> } | null>(null);

/** Smallest zoom of the first view and the height the canvas takes: its content, between the least and a share of the window. */
const FIT_MIN_ZOOM = 0.7;
const HEIGHT = { min: 176, maxViewport: 0.6 } as const;
const {
  build,
  onMove,
  reset: resetMoves,
  moved,
} = useMovedLayout<GraphNode, GraphEdge>(
  (room) => {
    const g = graph.value;
    // The layout fits the room the buttons and the edge of the box leave.
    return g === null
      ? null
      : layoutGraph(
          g,
          orientation.value,
          room - CANVAS_INSETS.left - CANVAS_INSETS.right,
        );
  },
  (layout, places) => moveNodes(layout, places, COLUMN_PITCH),
  [graph, orientation],
);

const section = ref<HTMLElement | null>(null);
defineExpose({
  /** Focuses the node of an item (its chunk, or its group); the first node of the graph when it has none. */
  async focusItem(itemRef: string): Promise<void> {
    const g = graph.value;
    const node = g === null ? undefined : nodeOf(g, itemRef);
    if (node !== undefined) await canvas.value?.focusNode(node.id);
    else
      section.value
        ?.querySelector<HTMLElement>('[data-testid="graph-node"]')
        ?.focus();
  },
});

async function toggleDocument(key: string): Promise<void> {
  const next = new Set(expanded.value);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  expanded.value = next;
  // The group node may be gone: the focus goes to the document node, never to the body.
  await canvas.value?.focusNode(`source:${key}`);
}
function press(n: GraphNode): void {
  if (n.ref !== null) {
    // Pressing the picked node again lets go of it.
    if (n.ref === props.selected) emit("clear");
    else emit("pick", n.ref);
  } else if (n.toggles !== null) void toggleDocument(n.toggles);
}
const pressable = (n: GraphNode): boolean =>
  n.ref !== null || n.toggles !== null;

/** The path of the picked item; null with no pick, or when its document is out of the graph. */
const highlight = computed(() => {
  const g = graph.value;
  return g === null || props.selected == null
    ? null
    : lineagePath(g, props.selected);
});
const nodeAttrs = (n: GraphNode): Record<string, string | undefined> => ({
  "data-highlighted": highlight.value?.nodes.has(n.id) ? "true" : undefined,
  "aria-pressed": n.ref === null ? undefined : String(n.ref === props.selected),
});
const edgeAttrs = (e: GraphEdge): Record<string, string | undefined> => ({
  "data-highlighted": highlight.value?.edges.has(e.id) ? "true" : undefined,
});

const ICON: Record<NodeState, Component> = {
  current: CircleCheck,
  stale: FileClock,
  ambiguous: Split,
  unknown: CircleHelp,
  not_measured: CircleMinus,
  failed: CircleX,
};
const TONE: Record<NodeState, StateTone> = {
  current: "ok",
  stale: "attention",
  ambiguous: "neutral",
  unknown: "neutral",
  not_measured: "neutral",
  failed: "failed",
};
const LOOK: Record<NodeState, NodeLook> = {
  current: "plain",
  stale: "attention",
  ambiguous: "unclear",
  unknown: "unclear",
  not_measured: "plain",
  failed: "failed",
};
/** Edge colour by tone: the data colour, or the one of the state it tells about. */
const EDGE: Record<GraphEdge["tone"], string> = {
  neutral: EDGE_STROKE.data,
  attention: EDGE_STROKE.attention,
  failed: EDGE_STROKE.failed,
};
const LEGEND: LegendItem[] = [
  { label: "Source known", line: "solid" },
  { label: "Source not known", line: "dotted" },
  { label: "Current", state: { icon: CircleCheck, tone: "ok", look: "plain" } },
  {
    label: "Stale",
    state: { icon: FileClock, tone: "attention", look: "attention" },
  },
  {
    label: "Unknown",
    state: { icon: CircleHelp, tone: "neutral", look: "unclear" },
  },
  {
    label: "Unclear",
    state: { icon: Split, tone: "neutral", look: "unclear" },
  },
  {
    label: "Not measured",
    state: { icon: CircleMinus, tone: "neutral", look: "plain" },
  },
  { label: "Failed", state: { icon: CircleX, tone: "failed", look: "failed" } },
];
const iconOf = (n: GraphNode): Component =>
  n.state === "stale" && n.deleted ? Trash2 : ICON[n.state];

/** The same data does not animate again (turn tabs, closing and reopening). */
const played = useLineagePlayed();
const signature = computed(() => {
  const nodes = (graph.value?.nodes ?? []).map((n) => `${n.id}:${n.state}`);
  return [props.turn.ref, ...nodes].join("|");
});
const animating = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined;
onMounted(() => {
  const seen = played.value.includes(signature.value);
  if (seen) return;
  played.value = [...played.value, signature.value];
  animating.value = true;
  timer = setTimeout(() => (animating.value = false), 1300);
});
onBeforeUnmount(() => clearTimeout(timer));
</script>

<template>
  <section
    v-if="graph"
    ref="section"
    :class="['mb-2', animating ? 'lg-animating' : '']"
    data-testid="lineage-graph-section"
  >
    <div class="flex items-center gap-1.5">
      <h3 class="flex items-baseline gap-1.5 text-sm">
        <span class="font-medium">Lineage</span>
        <span class="text-muted-foreground" data-testid="graph-summary">
          {{ graph.summary }}</span
        >
      </h3>
      <InfoPopover
        label="the lineage graph"
        text="Each line goes from a document to the version the agent was served, to the chunk it received. Whether the model used a chunk in its answer is not collected in this version."
        testid="lineage-graph-info"
      />
    </div>

    <div class="mt-1">
      <LazyFlowCanvas
        ref="canvas"
        :build="build"
        testid="lineage-graph"
        :label="`Lineage of the context delivered: ${graph.summary}`"
        :fit-min-zoom="FIT_MIN_ZOOM"
        :height="HEIGHT"
        scrolls-page
        controls
        :minimap="orientation === 'horizontal'"
        background
        arrows
        draggable
        :moved="moved"
        :pressable="pressable"
        :look="(n: GraphNode) => NODE_LOOK[LOOK[n.state]]"
        :node-attrs="nodeAttrs"
        :edge-attrs="edgeAttrs"
        :highlight="highlight"
        :expanded-of="
          (n: GraphNode) => (n.toggles !== null ? n.expanded : undefined)
        "
        :edge-class="
          (e: GraphEdge) =>
            e.dotted && e.tone === 'neutral' ? EDGE_STROKE.dotted : EDGE[e.tone]
        "
        :label-class="EDGE_LABEL_ATTENTION"
        @press="press"
        @move="onMove"
        @reset-layout="resetMoves"
      >
        <template #node="{ node: n }">
          <GraphNodeCard
            :icon="iconOf(n)"
            :tone="TONE[n.state]"
            :label="n.label"
            :sub="n.sub"
          >
            <template #lead>
              <Database
                v-if="n.kind === 'record'"
                class="size-3.5 shrink-0 text-muted-foreground"
                aria-hidden="true"
                data-testid="graph-record-mark"
              />
            </template>
            <template #trail>
              <span
                v-if="n.changedAfter"
                class="size-1.5 shrink-0 rounded-full bg-muted-foreground"
                aria-hidden="true"
                data-testid="graph-changed-after"
              />
            </template>
          </GraphNodeCard>
        </template>
      </LazyFlowCanvas>

      <p
        v-if="graph.hiddenChunks > 0"
        class="mt-2 text-sm text-muted-foreground"
        data-testid="graph-more"
      >
        +{{ graph.hiddenChunks }} more
        {{
          graph.hiddenRecords > 0
            ? graph.hiddenChunks === 1
              ? "item"
              : "items"
            : graph.hiddenChunks === 1
              ? "chunk"
              : "chunks"
        }}
        in {{ graph.hiddenDocuments }}
        {{
          graph.hiddenRecords > 0
            ? graph.hiddenDocuments === 1
              ? "source"
              : "sources"
            : graph.hiddenDocuments === 1
              ? "document"
              : "documents"
        }}
        ·
        <a
          :href="listHref"
          class="text-primary underline-offset-2 hover:underline"
          >see the list</a
        >
      </p>

      <GraphLegend class="mt-2" :items="LEGEND" testid="graph-legend" />
    </div>
  </section>
  <PlainUnavailable
    v-else-if="(missingRetrieval?.length ?? 0) > 0"
    :text="RETRIEVAL_NOT_MEASURED"
    label="retrieval"
    testid="unavailable-retrieval-lineage"
    :missing="missingRetrieval ?? []"
  />
  <p
    v-else
    class="px-3.5 py-3 text-sm text-muted-foreground"
    data-testid="panel-lineage-empty"
  >
    This turn delivered no chunks or records, so there is no lineage to show.
  </p>
</template>
