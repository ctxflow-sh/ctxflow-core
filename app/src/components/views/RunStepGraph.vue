<script setup lang="ts">
/**
 * The step graph of a pipeline run on the shared canvas: one card per step name (a box around the steps
 * it holds), data edges that carry what flows (`8 page`) and open to their items when pressed, dotted
 * order edges, the path of a picked item lit and the rest dimmed. It only draws what it is given; the
 * reads and the URL state are the page's.
 */
import { List } from "@lucide/vue";
import { useMediaQuery, useMounted, useTimeoutFn } from "@vueuse/core";
import { computed, defineAsyncComponent, ref, watch } from "vue";
import type { PipelineRunGraph, RunItem } from "#shared/pipelines";
import { Button } from "@/components/ui/button";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import RunEdgeStrip from "@/components/views/RunEdgeStrip.vue";
import RunStepCard from "@/components/views/RunStepCard.vue";
import type { PickedItem } from "@/composables/useRunPageState";
import {
  edgeItemCount,
  highlightOf,
  itemsLabel,
  layoutRun,
  projectRun,
  type RunEdge,
  type RunNode,
} from "@/lib/run-graph";

/** The graph library loads with the first graph on screen, not with the page. */
const FlowCanvas = defineAsyncComponent(
  () => import("@/components/views/FlowCanvas.vue"),
);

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
function build(): ReturnType<typeof layoutRun> {
  return layoutRun(props.graph, model.value, orientation.value);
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
const flows = computed(() =>
  model.value.dataEdges.map((e) => ({
    edge: e,
    text: `${e.from} → ${e.to}`,
    items: itemsLabel(e.items),
    count: edgeItemCount(e),
  })),
);
</script>

<template>
  <div class="flex h-full min-h-0 flex-col gap-1.5">
    <div
      :class="['min-h-0 flex-1', entering ? 'lg-animating' : '']"
      data-testid="run-graph-block"
    >
      <FlowCanvas
        ref="canvas"
        :build="build"
        label="Step graph of the run"
        :testid="testid ?? 'run-step-graph'"
        mode="fill"
        controls
        :minimap="orientation === 'horizontal'"
        background
        :pressable="pressable"
        :hosts="hosts"
        :look="look"
        :edge-class="edgeClass"
        :edges-pressable="edgePressable"
        :node-attrs="nodeAttrs"
        :edge-attrs="edgeAttrs"
        :highlight="highlight"
        label-class="text-primary"
        @press="(n: RunNode) => n.kind === 'step' && emit('pressStep', n.id)"
        @press-edge="pressEdge"
      >
        <template
          #node="{ node: n, container }: { node: RunNode; container: boolean }"
        >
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
      </FlowCanvas>
    </div>

    <div
      class="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-1 px-3 text-xs text-muted-foreground sm:px-4"
      data-testid="run-graph-legend"
    >
      <span class="flex items-center gap-1.5">
        <svg class="h-2 w-7" aria-hidden="true">
          <line
            x1="0"
            y1="4"
            x2="28"
            y2="4"
            class="stroke-primary/80"
            stroke-width="2"
          />
        </svg>
        data: what one step outputs and the next takes
      </span>
      <span class="flex items-center gap-1.5">
        <svg class="h-2 w-7" aria-hidden="true">
          <line
            x1="0"
            y1="4"
            x2="28"
            y2="4"
            class="stroke-muted-foreground/60"
            stroke-width="2"
            stroke-dasharray="2 5"
            stroke-linecap="round"
          />
        </svg>
        order only: the step declares no data
      </span>
      <Popover v-if="flows.length > 0">
        <PopoverTrigger as-child>
          <Button
            variant="ghost"
            size="xs"
            class="ml-auto"
            data-testid="run-graph-flows"
          >
            <List aria-hidden="true" /> Data flows ({{ flows.length }})
          </Button>
        </PopoverTrigger>
        <PopoverContent align="end" class="max-h-80 w-96 overflow-auto p-1">
          <ul>
            <li v-for="f in flows" :key="f.edge.id">
              <button
                type="button"
                class="flex w-full items-center justify-between gap-3 rounded-sm px-2 py-1.5 text-left text-xs outline-none hover:bg-accent focus-visible:bg-accent"
                data-testid="run-graph-flow"
                :data-edge-id="f.edge.id"
                @click="emit('pressEdge', f.edge.id)"
              >
                <span class="min-w-0 truncate">{{ f.text }}</span>
                <span class="shrink-0 text-primary">{{ f.items }}</span>
              </button>
            </li>
          </ul>
        </PopoverContent>
      </Popover>
    </div>
  </div>
</template>
