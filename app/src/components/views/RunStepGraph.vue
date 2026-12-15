<script setup lang="ts">
/**
 * The step graph of a pipeline run on the shared canvas: one card per step name (a box around the steps
 * it holds), data edges that carry what flows (`8 page`) and open to their items when pressed, dotted
 * order edges, the path of a picked item lit and the rest dimmed. It only draws what it is given; the
 * reads and the URL state are the page's.
 */
import {
  refDebounced,
  useElementSize,
  useMediaQuery,
  useMounted,
} from "@vueuse/core";
import { computed, onMounted, ref, shallowRef, watch } from "vue";
import type { PipelineRunGraph, RunItem } from "#shared/pipelines";
import LazyFlowCanvas from "@/components/views/LazyFlowCanvas.vue";
import RunEdgeItems from "@/components/views/RunEdgeItems.vue";
import RunStepCard from "@/components/views/RunStepCard.vue";
import type { PickedItem } from "@/composables/useRunPageState";
import {
  highlightOf,
  projectRun,
  type RunEdge,
  type RunStepNode,
} from "@/lib/run-graph";
import { layoutRun, moveNodes, remeasure } from "@/lib/run-layout";

const props = defineProps<{
  graph: PipelineRunGraph;
  /** Id of the data edge opened to its items (a panel hangs from it). */
  expanded: string | null;
  /** The chips of the opened edge; null while they load. */
  chips: RunItem[] | null;
  /** Step id the item list is narrowed to. */
  stepFilter: string | null;
  picked: PickedItem | null;
  /** The path of the picked item: lights its nodes and edges. */
  path: {
    nodes: readonly string[];
    edges: readonly string[];
    ends: readonly { node: string; kind: string }[];
  } | null;
}>();
const emit = defineEmits<{
  pressStep: [id: string];
  pressEdge: [id: string];
  closeEdge: [];
  more: [edgeId: string];
  pick: [item: RunItem];
}>();

const mounted = useMounted();
const phone = useMediaQuery("(max-width: 639px)");
const orientation = computed(() =>
  mounted.value && phone.value ? "vertical" : "horizontal",
);
const model = computed(() => projectRun(props.graph));
/** The block the canvas fills: its height tells how many rows the graph can have. It settles before the graph is laid out again, so dragging the panel does no layout work. */
const block = ref<HTMLElement | null>(null);
const { height: liveHeight } = useElementSize(block, {
  width: 0,
  height: 480,
});
const blockHeight = refDebounced(liveHeight, 200);
/** The medium weight of the page font may not be loaded at the first layout: the cards and labels are measured again once it is. */
const fonts = ref(0);
onMounted(() => {
  const family = getComputedStyle(document.body).fontFamily;
  void Promise.all([
    document.fonts.load(`500 14px ${family}`),
    document.fonts.load(`500 13px ${family}`),
  ]).then(() => {
    remeasure();
    fonts.value++;
  });
});
/** What the reader moved by hand, and the layout it was moved on: it is kept (no new fold) until the reader resets it, the graph changes or the way it reads does. */
const moved = ref<ReadonlyMap<string, { x: number; y: number }>>(new Map());
const base = shallowRef<ReturnType<typeof layoutRun>>(null);
const movedLayout = computed(() =>
  base.value === null || moved.value.size === 0
    ? null
    : moveNodes(base.value, model.value, moved.value),
);
/** The room of the last layout the canvas asked for. */
let lastRoom = 0;
function build(room: number): ReturnType<typeof layoutRun> {
  // Reading the counter makes a font load re-run the layout.
  if (fonts.value < 0) return null;
  lastRoom = room;
  if (movedLayout.value !== null) return movedLayout.value;
  return layoutRun(
    props.graph,
    model.value,
    orientation.value,
    room,
    blockHeight.value,
  );
}
/** A drag ended: the first one fixes the layout that was on screen. */
function onMove(places: { id: string; x: number; y: number }[]): void {
  base.value ??= layoutRun(
    props.graph,
    model.value,
    orientation.value,
    lastRoom,
    blockHeight.value,
  );
  moved.value = new Map([
    ...moved.value,
    ...places.map((p): [string, { x: number; y: number }] => [
      p.id,
      { x: p.x, y: p.y },
    ]),
  ]);
}
function resetMoves(): void {
  moved.value = new Map();
  base.value = null;
}
watch([() => props.graph, orientation], resetMoves);
const highlight = computed(() =>
  props.path === null ? null : highlightOf(props.graph, props.path),
);
const ends = computed(
  () => new Map((props.path?.ends ?? []).map((e) => [e.node, e.kind])),
);

const pressable = (): boolean => true;
const edgePressable = (e: RunEdge): boolean => !e.dotted;
const edgeExpanded = (e: RunEdge): boolean | undefined =>
  e.dotted ? undefined : e.id === props.expanded;

function look(n: RunStepNode): string {
  const classes = [
    // A box that holds steps: a visible frame and fill, so the nesting reads at a glance.
    n.container
      ? "border-muted-foreground/50! bg-muted-foreground/[0.06]!"
      : "",
    n.state === "failed" ? "border-destructive/70 bg-destructive/5" : "",
    ends.value.has(n.id) ? "border-warning" : "",
    props.stepFilter === n.id ? "ring-2 ring-primary/70 border-primary" : "",
    "relative",
  ];
  return classes.join(" ");
}
function edgeClass(e: RunEdge): string {
  if (e.id === props.expanded) return "stroke-primary [stroke-width:3]";
  if (e.dotted) return "stroke-muted-foreground/50";
  if (e.faint) return "stroke-primary/35 [stroke-width:1.5]";
  return "stroke-primary/80";
}
const nodeAttrs = (n: RunStepNode): Record<string, string | undefined> => ({
  "data-step": n.step.name,
  "data-executions": String(n.step.executions),
  "data-highlighted": highlight.value?.nodes.has(n.id) ? "true" : undefined,
  "data-end": ends.value.get(n.id) === undefined ? undefined : "true",
  "data-filtered": props.stepFilter === n.id ? "true" : undefined,
});
const edgeAttrs = (e: RunEdge): Record<string, string | undefined> => ({
  "data-edge-kind": e.source.kind,
  "data-edge-id": e.source.id,
  "data-container": e.source.container ? "true" : undefined,
  "data-highlighted": highlight.value?.edges.has(e.id) ? "true" : undefined,
  "data-expanded": e.id === props.expanded ? "true" : undefined,
});
const edgeName = (e: RunEdge): string =>
  `${e.label ?? "Items"} from ${e.source.from} to ${e.source.to}`;
const expandedEdge = computed(() =>
  props.expanded === null
    ? null
    : (props.graph.edges.find((e) => e.id === props.expanded) ?? null),
);

const canvas = ref<{
  fit: () => void;
  focusEdge: (id: string) => Promise<void>;
} | null>(null);
watch(
  () => props.graph,
  () => canvas.value?.fit(),
);
defineExpose({
  /** Moves the focus to the button of the data edge `id` on the graph. */
  focusEdge: async (id: string): Promise<void> => canvas.value?.focusEdge(id),
});
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <div
      ref="block"
      class="fc-enter min-h-0 flex-1"
      data-testid="run-graph-block"
    >
      <LazyFlowCanvas
        ref="canvas"
        :build="build"
        label="Step graph of the run"
        testid="run-step-graph"
        mode="fill"
        :fit-min-zoom="0.7"
        controls
        :minimap="orientation === 'horizontal'"
        background
        arrows
        draggable
        :moved="moved.size > 0"
        :pressable="pressable"
        :look="look"
        :edge-class="edgeClass"
        :edges-pressable="edgePressable"
        :edge-expanded-of="edgeExpanded"
        :overlay-edge="expanded"
        :edge-label-of="edgeName"
        :node-attrs="nodeAttrs"
        :edge-attrs="edgeAttrs"
        :highlight="highlight"
        label-class="font-medium text-primary !text-[13px]"
        @press="(n: RunStepNode) => emit('pressStep', n.id)"
        @press-edge="(e: RunEdge) => emit('pressEdge', e.id)"
        @press-pane="expandedEdge !== null && emit('closeEdge')"
        @move="onMove"
        @reset-layout="resetMoves"
      >
        <template #node="{ node: n, container }">
          <RunStepCard
            :node="n"
            :container="container"
            :end-kind="ends.get(n.id) ?? null"
          />
        </template>
        <template #overlay>
          <RunEdgeItems
            v-if="expandedEdge"
            :edge="expandedEdge"
            :chips="chips"
            :picked="picked"
            @close="emit('closeEdge')"
            @more="emit('more', expandedEdge.id)"
            @pick="emit('pick', $event)"
          />
        </template>
      </LazyFlowCanvas>
    </div>
  </div>
</template>
