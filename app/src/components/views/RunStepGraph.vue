<script setup lang="ts">
/**
 * The step graph of a pipeline run on the shared canvas: one card per step name (a box around the steps
 * it holds), data edges that carry what flows (`8 page`) and open to their items when pressed, dotted
 * order edges, the path of a picked item lit and the rest dimmed. It only draws what it is given; the
 * reads and the URL state are the page's.
 */
import {
  useElementSize,
  useMediaQuery,
  useMounted,
  useTimeoutFn,
} from "@vueuse/core";
import { computed, ref, watch } from "vue";
import type { PipelineRunGraph, RunItem } from "#shared/pipelines";
import LazyFlowCanvas from "@/components/views/LazyFlowCanvas.vue";
import RunEdgeStrip from "@/components/views/RunEdgeStrip.vue";
import RunStepCard from "@/components/views/RunStepCard.vue";
import type { PickedItem } from "@/composables/useRunPageState";
import {
  highlightOf,
  layoutRun,
  projectRun,
  type RunEdge,
  type RunNode,
} from "@/lib/run-graph";

const props = defineProps<{
  graph: PipelineRunGraph;
  /** Id of the data edge opened to its chips. */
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
  /** The canvas fills its parent (`fill`). */
  testid?: string;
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
const model = computed(() => projectRun(props.graph, props.expanded));
/** The block the canvas fills: its height tells how many rows the graph can have. */
const block = ref<HTMLElement | null>(null);
const { height: blockHeight } = useElementSize(block, {
  width: 0,
  height: 480,
});
function build(room: number): ReturnType<typeof layoutRun> {
  return layoutRun(
    props.graph,
    model.value,
    orientation.value,
    room,
    blockHeight.value,
  );
}
const highlight = computed(() =>
  props.path === null ? null : highlightOf(props.graph, props.path),
);
const ends = computed(
  () => new Map((props.path?.ends ?? []).map((e) => [e.node, e.kind])),
);

/** The first draw eases in; it is off again once it ran, so later changes do not replay it. */
const entering = ref(true);
useTimeoutFn(() => (entering.value = false), 1400);

const pressable = (n: RunNode): boolean => n.kind === "step";
const hosts = (n: RunNode): boolean => n.kind === "strip";
const edgePressable = (e: RunEdge): boolean => !e.dotted;

function look(n: RunNode): string {
  if (n.kind === "strip") return "border-primary/60 bg-card";
  const classes = [
    // A box that holds steps: a visible frame and fill, so the nesting reads at a glance.
    n.container ? "border-muted-foreground/50! bg-foreground/[0.045]!" : "",
    n.state === "failed" ? "border-destructive/70 bg-destructive/5" : "",
    ends.value.has(n.id) ? "border-warning" : "",
    props.stepFilter === n.id ? "ring-2 ring-primary/70 border-primary" : "",
    "relative",
  ];
  return classes.join(" ");
}
function edgeClass(e: RunEdge): string {
  if (e.dotted) return "stroke-muted-foreground/45";
  if (e.faint) return "stroke-primary/35 [stroke-width:1.5]";
  return "stroke-primary/80";
}
const nodeAttrs = (n: RunNode): Record<string, string | undefined> =>
  n.kind === "step"
    ? {
        "data-step": n.step.name,
        "data-executions": String(n.step.executions),
        "data-highlighted": highlight.value?.nodes.has(n.id)
          ? "true"
          : undefined,
        "data-end": ends.value.get(n.id) === undefined ? undefined : "true",
        "data-filtered": props.stepFilter === n.id ? "true" : undefined,
      }
    : { "data-edge-id": n.edge.id };
const edgeAttrs = (e: RunEdge): Record<string, string | undefined> => ({
  "data-edge-kind": e.source.kind,
  "data-edge-id": e.source.id,
  "data-container": e.source.container ? "true" : undefined,
  "data-highlighted": highlight.value?.edges.has(e.id) ? "true" : undefined,
  "data-expanded": e.id !== e.source.id ? "true" : undefined,
});
const edgeName = (e: RunEdge): string =>
  `${e.label ?? "Items"} from ${e.source.from} to ${e.source.to}`;
function pressEdge(e: RunEdge): void {
  if (e.dotted) return;
  if (e.id !== e.source.id) emit("closeEdge");
  else emit("pressEdge", e.id);
}

const canvas = ref<{ fit: () => void } | null>(null);
watch(
  () => props.graph,
  () => canvas.value?.fit(),
);
</script>

<template>
  <div class="flex h-full min-h-0 flex-col">
    <div
      ref="block"
      :class="['min-h-0 flex-1', entering ? 'lg-animating' : '']"
      data-testid="run-graph-block"
    >
      <LazyFlowCanvas
        ref="canvas"
        :build="build"
        label="Step graph of the run"
        :testid="testid ?? 'run-step-graph'"
        mode="fill"
        :fit-min-zoom="0.7"
        controls
        :minimap="orientation === 'horizontal'"
        background
        :pressable="pressable"
        :hosts="hosts"
        :look="look"
        :edge-class="edgeClass"
        :edges-pressable="edgePressable"
        :edge-label-of="edgeName"
        :node-attrs="nodeAttrs"
        :edge-attrs="edgeAttrs"
        :highlight="highlight"
        label-class="font-medium text-primary !text-[13px]"
        @press="(n: RunNode) => n.kind === 'step' && emit('pressStep', n.id)"
        @press-edge="pressEdge"
      >
        <template #node="{ node: n, container }">
          <RunEdgeStrip
            v-if="n.kind === 'strip'"
            :node="n"
            :chips="chips"
            :picked="picked"
            @close="emit('closeEdge')"
            @more="emit('more', n.edge.id)"
            @pick="emit('pick', $event)"
          />
          <RunStepCard
            v-else
            :node="n"
            :container="container"
            :end-kind="ends.get(n.id) ?? null"
          />
        </template>
      </LazyFlowCanvas>
    </div>
  </div>
</template>
