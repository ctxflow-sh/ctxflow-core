<script setup lang="ts">
/**
 * The lineage of the context of a turn as a graph (spec 5-4): Source → Version served → Chunk →
 * Retrieval → Answer. It augments the chunk list, which stays below as the text equivalent. Nodes
 * are HTML boxes over an SVG of edges, so they keep native focus, names and truncation. A stale
 * node differs by shape (double border and an icon) and by its word, not only by colour; red is
 * for a failed call only. The entrance animation runs once on mount and not at all with
 * `prefers-reduced-motion: reduce`.
 */
import {
  ChevronRight,
  CircleCheck,
  CircleHelp,
  CircleMinus,
  CircleX,
  FileClock,
  Split,
  Trash2,
} from "@lucide/vue";
import { useElementSize, useMediaQuery } from "@vueuse/core";
import type { Component } from "vue";
import type { TurnDetail } from "#shared/agent-read";
import InfoPopover from "@/components/views/InfoPopover.vue";
import {
  buildLineageGraph,
  layoutGraph,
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

/** Phone width (Tailwind `sm`): the graph turns vertical and groups the chunks by document. */
const phone = useMediaQuery("(max-width: 639px)");
const expanded = ref<ReadonlySet<string>>(new Set());
const graph = computed(() =>
  buildLineageGraph(props.turn, props.calls, {
    compact: phone.value,
    expanded: expanded.value,
  }),
);

const scroller = ref<HTMLElement | null>(null);
const { width: room } = useElementSize(scroller, { width: 880, height: 0 });
const orientation = computed(() => (phone.value ? "vertical" : "horizontal"));
const layout = computed(() => {
  const g = graph.value;
  return g === null
    ? null
    : layoutGraph(g, orientation.value, Math.max(room.value, 280));
});

/** Open on its own with a stale or unclear chunk, and always on a phone; the reader can toggle. */
const userOpen = ref<boolean | null>(null);
const open = computed(
  () => userOpen.value ?? (phone.value || graph.value?.attention === true),
);
const bodyId = useId();

function toggleDocument(key: string): void {
  const next = new Set(expanded.value);
  if (next.has(key)) next.delete(key);
  else next.add(key);
  expanded.value = next;
}
function press(n: GraphNode): void {
  if (n.ref !== null) emit("openChunk", n.ref);
  else if (n.toggles !== null) toggleDocument(n.toggles);
}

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
const played = useState<string[]>("lineage-graph-played", () => []);
const signature = computed(() => {
  const nodes = (graph.value?.nodes ?? []).map((n) => `${n.id}:${n.state}`);
  return [props.turn.ref, ...nodes].join("|");
});
const animating = ref(!played.value.includes(signature.value));
const settled = ref(false);
let timer: ReturnType<typeof setTimeout> | undefined;
onMounted(() => {
  if (animating.value) {
    played.value = [...played.value, signature.value];
    timer = setTimeout(() => {
      animating.value = false;
      settled.value = true;
    }, 1300);
  } else {
    timer = setTimeout(() => (settled.value = true), 200);
  }
});
onBeforeUnmount(() => clearTimeout(timer));
</script>

<template>
  <section
    v-if="graph && layout"
    :class="[
      'lg-root mb-3',
      animating ? 'lg-animating' : '',
      settled ? 'lg-settled' : '',
    ]"
    data-testid="lineage-graph-section"
  >
    <div class="flex items-center gap-1.5">
      <button
        type="button"
        class="inline-flex min-w-0 items-center gap-1.5 rounded-md py-1 pr-1.5 text-left text-sm outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
        :aria-expanded="open"
        :aria-controls="bodyId"
        data-testid="lineage-graph-toggle"
        @click="userOpen = !open"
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
        text="Each line goes from a document to the version the agent was served, to the chunk it received. Whether the model used a chunk in its answer is not collected in this version (S7)."
        code="S7"
        testid="lineage-graph-info"
      />
    </div>

    <div v-if="open" :id="bodyId" class="mt-1">
      <div
        ref="scroller"
        class="overflow-x-auto rounded-lg border border-border bg-card p-3"
      >
        <div
          class="relative mx-auto"
          :style="{ width: `${layout.width}px`, height: `${layout.height}px` }"
          role="group"
          :aria-label="`Lineage of the context delivered: ${graph.summary}`"
          data-testid="lineage-graph"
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
                stroke-width="1.5"
                :class="[
                  'lg-edge',
                  EDGE[e.edge.tone],
                  e.edge.dotted ? 'lg-dotted' : '',
                ]"
                :style="{ '--c': e.column }"
                data-testid="graph-edge"
                :data-from="e.edge.from"
                :data-to="e.edge.to"
              />
            </TransitionGroup>
          </svg>
          <TransitionGroup name="lg" tag="div" class="absolute inset-0">
            <span
              v-for="e in layout.edges.filter((x) => x.edge.label !== null)"
              :key="`label:${e.edge.id}`"
              class="lg-label pointer-events-none absolute -translate-x-1/2 -translate-y-1/2 rounded bg-card px-1 text-xs whitespace-nowrap text-warning"
              :style="{ left: `${e.mx}px`, top: `${e.my}px`, '--c': e.column }"
              aria-hidden="true"
              data-testid="graph-edge-label"
              >{{ e.edge.label }}</span
            >
          </TransitionGroup>
          <TransitionGroup name="lg" tag="div" class="absolute inset-0">
            <component
              :is="
                n.node.ref !== null || n.node.toggles !== null
                  ? 'button'
                  : 'div'
              "
              v-for="n in layout.nodes"
              :key="n.node.id"
              :type="
                n.node.ref !== null || n.node.toggles !== null
                  ? 'button'
                  : undefined
              "
              :tabindex="
                n.node.ref !== null || n.node.toggles !== null ? undefined : 0
              "
              :role="
                n.node.ref !== null || n.node.toggles !== null
                  ? undefined
                  : 'group'
              "
              :aria-label="n.node.aria"
              :aria-expanded="
                n.node.toggles !== null ? n.node.expanded : undefined
              "
              :title="n.node.title"
              :class="[
                'lg-node absolute flex flex-col justify-center gap-0.5 rounded-md border bg-card px-2 text-left outline-none focus-visible:ring-3 focus-visible:ring-ring/50',
                LOOK[n.node.state],
                n.node.ref !== null || n.node.toggles !== null
                  ? 'cursor-pointer hover:bg-accent/30'
                  : '',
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
              @click="press(n.node)"
            >
              <span class="flex min-w-0 items-center gap-1.5 text-sm">
                <component
                  :is="iconOf(n.node)"
                  :class="['size-3.5 shrink-0', TONE_TEXT[TONE[n.node.state]]]"
                  aria-hidden="true"
                />
                <span class="min-w-0 truncate" aria-hidden="true">{{
                  n.node.label
                }}</span>
                <span
                  v-if="n.node.changedAfter"
                  class="size-1.5 shrink-0 rounded-full bg-muted-foreground"
                  aria-hidden="true"
                  data-testid="graph-changed-after"
                />
              </span>
              <span
                v-if="n.node.sub"
                class="min-w-0 truncate text-xs text-muted-foreground"
                aria-hidden="true"
                >{{ n.node.sub }}</span
              >
            </component>
          </TransitionGroup>
        </div>
      </div>

      <p
        v-if="graph.hiddenChunks > 0"
        class="mt-2 text-sm text-muted-foreground"
        data-testid="graph-more"
      >
        +{{ graph.hiddenChunks }} more
        {{ graph.hiddenChunks === 1 ? "chunk" : "chunks" }} in
        {{ graph.hiddenDocuments }}
        {{ graph.hiddenDocuments === 1 ? "document" : "documents" }} ·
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

<style scoped>
.lg-settled .lg-node {
  transition:
    left 0.25s ease,
    top 0.25s ease,
    width 0.25s ease;
}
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
  .lg-root,
  .lg-root * {
    animation: none !important;
    transition: none !important;
  }
}
</style>
