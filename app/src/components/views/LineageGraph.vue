<script setup lang="ts">
/**
 * The lineage of the context of a turn as a graph: Source → Version served → Chunk →
 * Retrieval → Answer. It augments the chunk list, which stays below as the text equivalent. Nodes
 * are HTML boxes over an SVG of edges, so they keep native focus, names and truncation. A stale
 * node differs by shape (double border and an icon) and by its word, not only by colour; red is
 * for a failed call only. It is on the same canvas as the step graph: dotted background, zoom
 * buttons, minimap, drag to pan, nodes that can be moved. The page scrolls with the plain wheel; the
 * zoom is ctrl/cmd + wheel or pinch. The entrance animation runs once on mount and not at all with
 * `prefers-reduced-motion: reduce`.
 */

import { useLineagePlayed } from "@/composables/useLineagePlayed";
import { ref, computed, watch, onMounted, onBeforeUnmount, useId } from "vue";
import {
  ChevronRight,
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
import type { TurnDetail } from "#shared/agent-read";
import LazyFlowCanvas from "@/components/views/LazyFlowCanvas.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { useMovedLayout } from "@/composables/useMovedLayout";
import { FILL_INSETS } from "@/lib/graph-canvas";
import { moveNodes } from "@/lib/graph-layout";
import {
  buildLineageGraph,
  COLUMN_PITCH,
  layoutGraph,
  type GraphEdge,
  type GraphNode,
  type NodeState,
} from "@/lib/lineage-graph";
import { TONE_TEXT, type StateTone } from "@/lib/state-tone";
import type { CallRow } from "@/lib/turn-view";

const props = defineProps<{
  turn: TurnDetail;
  calls: CallRow[];
  /** Anchor of the chunk list, for "+N more". */
  listHref: string;
}>();
const emit = defineEmits<{ openChunk: [ref: string] }>();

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
const HEIGHT = { min: 320, maxViewport: 0.6 } as const;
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
          room - FILL_INSETS.left - FILL_INSETS.right,
        );
  },
  (layout, places) => moveNodes(layout, places, COLUMN_PITCH),
  [graph, orientation],
);

/** Open on its own with a stale or unclear chunk, and always on a phone; the reader can toggle. */
const userOpen = ref<boolean | null>(null);
const open = computed(
  () => userOpen.value ?? (phone.value || graph.value?.attention === true),
);
const bodyId = useId();

async function toggleDocument(key: string): Promise<void> {
  const next = new Set(expanded.value);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  expanded.value = next;
  // The group node may be gone: the focus goes to the document node, never to the body.
  await canvas.value?.focusNode(`source:${key}`);
}
function press(n: GraphNode): void {
  if (n.ref !== null) emit("openChunk", n.ref);
  else if (n.toggles !== null) void toggleDocument(n.toggles);
}
const pressable = (n: GraphNode): boolean =>
  n.ref !== null || n.toggles !== null;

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
const LOOK: Record<NodeState, string> = {
  current: "border-success/60",
  stale:
    "border-warning bg-warning/5 shadow-[0_0_0_2px_var(--card),0_0_0_3px_var(--warning)]",
  ambiguous: "border-dashed border-muted-foreground/70",
  unknown: "border-dashed border-muted-foreground/50",
  not_measured: "border-border",
  failed: "border-destructive bg-destructive/5",
};
const EDGE: Record<string, string> = {
  neutral: "stroke-muted-foreground/70",
  attention: "stroke-warning",
  failed: "stroke-destructive",
};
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
let skipEntrance = false;
/** The reader opened the graph: that always plays, the same data or not. */
let opened = false;
function play(force: boolean): void {
  const seen = played.value.includes(signature.value);
  if (!seen) played.value = [...played.value, signature.value];
  if (!force && (seen || skipEntrance)) return;
  animating.value = true;
  timer = setTimeout(() => (animating.value = false), 1300);
}
onMounted(() => {
  if (open.value) play(false);
});
watch(open, (now) => {
  if (now && mounted.value) play(opened);
  opened = false;
});
function toggle(): void {
  skipEntrance = false;
  opened = !open.value;
  userOpen.value = !open.value;
}
onBeforeUnmount(() => clearTimeout(timer));
</script>

<template>
  <section
    v-if="graph"
    :class="['mb-3', animating ? 'lg-animating' : '']"
    data-testid="lineage-graph-section"
  >
    <div class="flex items-center gap-1.5">
      <button
        type="button"
        class="inline-flex min-w-0 items-center gap-1.5 rounded-md py-1 pr-1.5 text-left text-sm outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
        :aria-expanded="open"
        :aria-controls="bodyId"
        data-testid="lineage-graph-toggle"
        @click="toggle"
      >
        <ChevronRight
          :class="[
            'size-4 shrink-0 text-muted-foreground transition-transform',
            open ? 'rotate-90' : '',
          ]"
          aria-hidden="true"
        />
        <span class="font-medium">Lineage</span>
        <span class="text-muted-foreground" data-testid="graph-summary">{{
          graph.summary
        }}</span>
      </button>
      <InfoPopover
        label="the lineage graph"
        text="Each line goes from a document to the version the agent was served, to the chunk it received. Whether the model used a chunk in its answer is not collected in this version."
        testid="lineage-graph-info"
      />
    </div>

    <div v-if="open" :id="bodyId" class="mt-1">
      <LazyFlowCanvas
        ref="canvas"
        :build="build"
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
        :look="(n: GraphNode) => LOOK[n.state]"
        :expanded-of="
          (n: GraphNode) => (n.toggles !== null ? n.expanded : undefined)
        "
        :edge-class="(e: GraphEdge) => EDGE[e.tone] ?? ''"
        @press="press"
        @move="onMove"
        @reset-layout="resetMoves"
      >
        <template #node="{ node: n }">
          <span class="flex min-w-0 items-center gap-1.5 text-xs sm:text-sm">
            <component
              :is="iconOf(n)"
              :class="['size-3.5 shrink-0', TONE_TEXT[TONE[n.state]]]"
              aria-hidden="true"
            />
            <Database
              v-if="n.kind === 'record'"
              class="size-3.5 shrink-0 text-muted-foreground"
              aria-hidden="true"
              data-testid="graph-record-mark"
            />
            <span class="min-w-0 truncate" aria-hidden="true">{{
              n.label
            }}</span>
            <span
              v-if="n.changedAfter"
              class="size-1.5 shrink-0 rounded-full bg-muted-foreground"
              aria-hidden="true"
              data-testid="graph-changed-after"
            />
          </span>
          <span
            v-if="n.sub"
            class="min-w-0 truncate text-xs text-muted-foreground"
            aria-hidden="true"
            >{{ n.sub }}</span
          >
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

      <ul
        class="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground"
        data-testid="graph-legend"
      >
        <li class="flex items-center gap-1.5">
          <span class="size-3 rounded-sm border border-success/60" />Current
        </li>
        <li class="flex items-center gap-1.5">
          <span
            class="size-3 rounded-sm border border-warning shadow-[0_0_0_1px_var(--card),0_0_0_2px_var(--warning)]"
          />Stale
        </li>
        <li class="flex items-center gap-1.5">
          <span
            class="size-3 rounded-sm border border-dashed border-muted-foreground/70"
          />Unclear or unknown
        </li>
        <li class="flex items-center gap-1.5">
          <span class="size-3 rounded-sm border border-border" />Not measured
        </li>
      </ul>
    </div>
  </section>
</template>
