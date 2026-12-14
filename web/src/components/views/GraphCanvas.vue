<script setup lang="ts" generic="N extends CanvasNode, E extends CanvasEdge">
import { ref, computed, nextTick } from "vue";
/**
 * The canvas of a graph: nodes are HTML boxes over an SVG of edges, so they
 * keep native focus, names and truncation. The model places the nodes (`build`, told how much room
 * the box has); the canvas paints them, keeps one tab stop for the whole graph with the arrow keys
 * between nodes, and lets the box scroll sideways (reachable by keyboard) when the graph is wider.
 * Node content and look come from the owner; the entrance animation is the owner's too (the
 * `lg-animating` class on an ancestor).
 */

import { RouterLink } from "vue-router";
import { useElementSize } from "@vueuse/core";
import type {
  CanvasEdge,
  CanvasLayout,
  CanvasNode,
  PlacedNode,
} from "@/lib/graph-canvas";

const props = withDefaults(
  defineProps<{
    /** Places the graph for `room` pixels; null when there is nothing to draw. */
    build: (room: number) => CanvasLayout<N, E> | null;
    /** Name of the graph for assistive tech. */
    label: string;
    scrollLabel: string;
    testid?: string;
    /** The node is a button (emits `press`); else a labelled image. */
    pressable: (node: N) => boolean;
    /** Border and background classes of a node. */
    look: (node: N) => string;
    /** Where a node leads when it is a link (a real anchor: new tab, middle click); undefined for a button or an image. */
    hrefOf?: (node: N) => string | undefined;
    /** `aria-expanded` of a node that toggles; undefined for none. */
    expandedOf?: (node: N) => boolean | undefined;
    edgeClass: (edge: E) => string;
    /** Extra attributes of a node and of an edge (`data-*`). */
    nodeAttrs?: (node: N) => Record<string, string | undefined>;
    edgeAttrs?: (edge: E) => Record<string, string | undefined>;
    /** Class of the text of an edge label. */
    labelClass?: string;
  }>(),
  {
    testid: "lineage-graph",
    expandedOf: undefined,
    hrefOf: undefined,
    nodeAttrs: undefined,
    edgeAttrs: undefined,
    labelClass: "text-warning",
  },
);
defineEmits<{ press: [node: N] }>();

/** The tag of a node: an anchor with a destination, a button when it acts, else a labelled image. */
function tagOf(node: N): typeof RouterLink | "button" | "div" {
  if (props.hrefOf?.(node) !== undefined) return RouterLink;
  return props.pressable(node) ? "button" : "div";
}

const scroller = ref<HTMLElement | null>(null);
const canvas = ref<HTMLElement | null>(null);
const { width: room } = useElementSize(scroller, { width: 880, height: 0 });
const layout = computed(() => props.build(Math.max(room.value, 280)));
/** The canvas is wider than its box: the box scrolls sideways and the keyboard can reach it. */
const scrolls = computed(
  () => layout.value !== null && layout.value.width > room.value + 1,
);

/** One tab stop for the whole graph (roving tabindex); the arrow keys move between nodes. */
const active = ref<string | null>(null);
const activeId = computed(() => {
  const nodes = layout.value?.nodes ?? [];
  return nodes.some((n) => n.node.id === active.value)
    ? active.value
    : (nodes[0]?.node.id ?? null);
});
/** Moves the focus to the node `id`. */
async function focusNode(id: string): Promise<void> {
  active.value = id;
  await nextTick();
  await nextTick();
  canvas.value
    ?.querySelector<HTMLElement>(`[data-node-id="${CSS.escape(id)}"]`)
    ?.focus();
}
defineExpose({ focusNode });

const DIRECTIONS: Record<string, [number, number]> = {
  ArrowRight: [1, 0],
  ArrowLeft: [-1, 0],
  ArrowDown: [0, 1],
  ArrowUp: [0, -1],
};
/** The nearest node in the direction of the key, favouring the one in line with the current. */
function neighbour(
  from: PlacedNode<N>,
  [dx, dy]: [number, number],
): string | null {
  let best: string | null = null;
  let bestScore = Infinity;
  for (const p of layout.value?.nodes ?? []) {
    const ax = p.x + p.width / 2 - (from.x + from.width / 2);
    const ay = p.y + p.height / 2 - (from.y + from.height / 2);
    const along = ax * dx + ay * dy;
    const across = Math.abs(ax * dy) + Math.abs(ay * dx);
    const score = along + 2 * across;
    if (along > 1 && score < bestScore) {
      best = p.node.id;
      bestScore = score;
    }
  }
  return best;
}
function onKey(e: KeyboardEvent): void {
  const nodes = layout.value?.nodes ?? [];
  const here = nodes.find((p) => p.node.id === activeId.value);
  let next: string | null | undefined = null;
  if (e.key === "Home") next = nodes[0]?.node.id;
  else if (e.key === "End") next = nodes.at(-1)?.node.id;
  else if (here !== undefined && e.key in DIRECTIONS) {
    next = neighbour(here, DIRECTIONS[e.key] ?? [0, 0]);
  }
  if (next === null || next === undefined) return;
  e.preventDefault();
  void focusNode(next);
}
</script>

<template>
  <div
    v-if="layout"
    ref="scroller"
    class="overflow-x-auto rounded-lg border border-border bg-card p-3 outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
    :tabindex="scrolls ? 0 : undefined"
    :role="scrolls ? 'region' : undefined"
    :aria-label="scrolls ? scrollLabel : undefined"
  >
    <div
      ref="canvas"
      class="relative mx-auto"
      :style="{ width: `${layout.width}px`, height: `${layout.height}px` }"
      role="group"
      :aria-label="label"
      :data-testid="testid"
      @keydown="onKey"
    >
      <svg
        class="absolute inset-0"
        :width="layout.width"
        :height="layout.height"
        aria-hidden="true"
        focusable="false"
      >
        <TransitionGroup name="lg" tag="g">
          <path
            v-for="e in layout.edges"
            :key="e.edge.id"
            :d="e.d"
            pathLength="1"
            fill="none"
            stroke-width="2"
            :class="[
              'lg-edge',
              edgeClass(e.edge),
              e.edge.dotted ? 'lg-dotted' : '',
            ]"
            :style="{ '--c': e.column }"
            data-testid="graph-edge"
            :data-from="e.edge.from"
            :data-to="e.edge.to"
            v-bind="edgeAttrs?.(e.edge)"
          />
        </TransitionGroup>
      </svg>
      <TransitionGroup name="lg" tag="div" class="absolute inset-0">
        <span
          v-for="e in layout.edges.filter((x) => x.edge.label !== null)"
          :key="`label:${e.edge.id}`"
          :class="[
            'lg-label pointer-events-none absolute -translate-x-1/2 -translate-y-1/2 rounded bg-card px-1 text-xs whitespace-nowrap',
            labelClass,
          ]"
          :style="{ left: `${e.mx}px`, top: `${e.my}px`, '--c': e.column }"
          aria-hidden="true"
          data-testid="graph-edge-label"
          >{{ e.edge.label }}</span
        >
      </TransitionGroup>
      <TransitionGroup name="lg" tag="div" class="absolute inset-0">
        <component
          :is="tagOf(n.node)"
          v-for="n in layout.nodes"
          :key="n.node.id"
          :to="hrefOf?.(n.node)"
          :type="
            hrefOf?.(n.node) === undefined && pressable(n.node)
              ? 'button'
              : undefined
          "
          :tabindex="n.node.id === activeId ? 0 : -1"
          :role="pressable(n.node) ? undefined : 'img'"
          :data-node-id="n.node.id"
          :aria-label="n.node.aria"
          :aria-expanded="expandedOf?.(n.node)"
          :title="n.node.title"
          :class="[
            'lg-node absolute flex flex-col justify-center gap-0.5 rounded-md border bg-card px-2 text-left outline-none focus-visible:ring-3 focus-visible:ring-ring/50',
            look(n.node),
            pressable(n.node) ? 'cursor-pointer hover:bg-accent/30' : '',
          ]"
          :style="{
            left: `${n.x}px`,
            top: `${n.y}px`,
            width: `${n.width}px`,
            height: `${n.height}px`,
            '--c': n.column,
            '--i': Math.min(n.index, 10),
          }"
          data-testid="graph-node"
          :data-kind="n.node.kind"
          :data-state="n.node.state"
          :data-ref="n.node.ref ?? undefined"
          v-bind="nodeAttrs?.(n.node)"
          @focus="active = n.node.id"
          @click="hrefOf?.(n.node) === undefined && $emit('press', n.node)"
        >
          <slot name="node" :node="n.node" />
        </component>
      </TransitionGroup>
    </div>
  </div>
</template>

<style scoped>
.lg-enter-active,
.lg-leave-active {
  transition: opacity 0.25s ease;
}
.lg-enter-from,
.lg-leave-to {
  opacity: 0;
}
.lg-leave-active {
  position: absolute;
}

/* One entrance on mount, 1.2 s at most: edges draw column by column, nodes fade in, stale pulses once. */
.lg-animating .lg-edge:not(.lg-dotted) {
  stroke-dasharray: 1;
  animation: lg-draw 0.4s ease-out backwards;
  animation-delay: calc(var(--c) * 0.14s);
}
.lg-animating .lg-dotted,
.lg-animating .lg-label {
  animation: lg-fade 0.4s ease-out backwards;
  animation-delay: calc(var(--c) * 0.14s + 0.1s);
}
.lg-animating .lg-node {
  animation: lg-in 0.3s ease-out backwards;
  animation-delay: calc(var(--c) * 0.14s + 0.05s + var(--i) * 0.015s);
}
.lg-animating .lg-node[data-state="stale"] {
  animation:
    lg-in 0.3s ease-out backwards,
    lg-pulse 0.45s ease-out 1;
  animation-delay: calc(var(--c) * 0.14s + 0.05s + var(--i) * 0.015s), 0.7s;
}
@keyframes lg-draw {
  from {
    stroke-dashoffset: 1;
  }
  to {
    stroke-dashoffset: 0;
  }
}
@keyframes lg-fade {
  from {
    opacity: 0;
  }
}
@keyframes lg-in {
  from {
    opacity: 0;
    transform: translateY(4px);
  }
}
@keyframes lg-pulse {
  40% {
    transform: scale(1.05);
  }
}

@media (prefers-reduced-motion: reduce) {
  .lg-node,
  .lg-edge,
  .lg-label {
    animation: none !important;
    transition: none !important;
  }
}
</style>
