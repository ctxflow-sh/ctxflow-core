<script setup lang="ts" generic="N extends CanvasNode, E extends CanvasEdge">
/**
 * The canvas of a graph, on `@xyflow/vue`: zoom, pan, fit, nested container nodes, optional controls,
 * minimap and dotted background. Nodes are HTML boxes (native focus, names, truncation). The model
 * places the nodes (`build`, told how much room the box has); the canvas paints them, keeps one
 * tab stop for the whole graph with the arrow keys between nodes, and animates. Node content and
 * look come from the owner; so does the entrance (the `lg-animating` class, staggered, or `fc-enter`,
 * one quick fade, on an ancestor). An `overlay` slot can hang a panel on an edge. It is the only file
 * that imports the graph library: use it through
 * `LazyFlowCanvas.vue`, which loads it on demand and keeps these types.
 *
 * The canvas fills its parent: the wheel pans. A graph inside a page that scrolls (`scrollsPage`)
 * lets the plain wheel scroll the page; the zoom is then ctrl / cmd + wheel, pinch or the buttons,
 * and a short hint says so the first time the wheel is used over the graph. `height` gives the
 * canvas a height of its own from its content, inside a range, for a graph the page does not size.
 */
import {
  Background,
  ControlButton,
  Controls,
  EdgeLabelRenderer,
  getBezierPath,
  getSmoothStepPath,
  Handle,
  MiniMap,
  Position,
  VueFlow,
  type Edge,
  type Node,
  type NodeChangeset,
  type NodeDragEvent,
  type ProOptions,
  type VueFlowInstance,
} from "@xyflow/vue";
import { Maximize, Minus, Plus, RotateCcw } from "@lucide/vue";
import {
  refDebounced,
  useElementSize,
  useMediaQuery,
  useMounted,
  useWindowSize,
} from "@vueuse/core";
import {
  computed,
  nextTick,
  onBeforeUnmount,
  ref,
  shallowRef,
  watch,
} from "vue";
import { RouterLink } from "vue-router";
import { CANVAS_MOTION, motionVars } from "@/lib/canvas-motion";
import { DOTTED_DASH } from "@/lib/graph-style";
import {
  CANVAS_INSETS,
  type CanvasEdge,
  type FlowCanvasEmits,
  type FlowCanvasProps,
  type FlowCanvasSlots,
  type CanvasNode,
  type CanvasLayout,
  type PlacedEdge,
  type PlacedNode,
} from "@/lib/graph-canvas";
import "@xyflow/vue/dist/base.css";

const props = withDefaults(defineProps<FlowCanvasProps<N, E>>(), {
  height: undefined,
  scrollsPage: false,
  controls: false,
  minimap: false,
  background: false,
  expandedOf: undefined,
  hrefOf: undefined,
  arrows: false,
  edgeExpandedOf: undefined,
  overlayEdge: null,
  edgesPressable: false,
  fitMinZoom: undefined,
  edgeLabelOf: undefined,
  nodeAttrs: undefined,
  edgeAttrs: undefined,
  labelClass: "text-warning",
  highlight: null,
  draggable: false,
  moved: false,
});
const emit = defineEmits<FlowCanvasEmits<N, E>>();
defineSlots<FlowCanvasSlots<N, E>>();

/** The tag of a node: an anchor with a destination, a button when it acts, else a labelled image. */
const TAGS = { link: RouterLink, button: "button", div: "div" } as const;
function tagOf(node: N): keyof typeof TAGS {
  if (props.hrefOf?.(node) !== undefined) return "link";
  return props.pressable(node) ? "button" : "div";
}

/** The edge can be clicked. */
function edgePressable(edge: E): boolean {
  const p = props.edgesPressable;
  return typeof p === "function" ? p(edge) : p;
}

/** The graph library's own attribution is not drawn. */
const PRO_OPTIONS: ProOptions = { hideAttribution: true };
/** Pixels the pointer must travel before a press on a node is a drag, not a click. */
const DRAG_THRESHOLD = 4;
const MIN_ZOOM = 0.2;
const MAX_ZOOM = 2;
/** Size of an arrowhead (its length) and the gap an overlay keeps from the label it is anchored to, in canvas pixels / pixels. */
const ARROW = 9;
const OVERLAY_GAP = 16;
const OVERLAY_MARGIN = 8;
/** Height of the canvas when its parent gives none and no `height` range is set. */
const DEFAULT_MIN_HEIGHT = 320;
/** The minimap: its size and the gap to the corner of the box, in pixels. */
const MINIMAP = { width: 150, height: 100, margin: 15, clear: 8 } as const;
/** How long the hint about the wheel stays on screen, in milliseconds. */
const HINT_MS = 2200;

const reduced = useMediaQuery("(prefers-reduced-motion: reduce)");
const vars = computed(() => motionVars(reduced.value));
/** The viewport is being dragged or zoomed: transitions and the moving dash pause, so it stays smooth. */
const moving = ref(false);

/** The instance of the flow, once it has started (`init`): the viewport moves go through it. */
const flow = shallowRef<VueFlowInstance | null>(null);
const root = ref<HTMLElement | null>(null);
const mounted = useMounted();
const { width: room, height: roomHeight } = useElementSize(root, {
  width: 880,
  height: 0,
});
const inner = computed(() => Math.max(room.value, 280));
/** The box has a size. In a hidden container (`display: none` above) it has none: the library stays unmounted, so it never fits a 0 x 0 view. */
const shown = computed(() => room.value > 0 && roomHeight.value > 0);
/** Nothing is built before the box is measured, so the first layout is for the real room. */
const layout = computed(() =>
  mounted.value ? props.build(inner.value) : null,
);
const { height: windowHeight } = useWindowSize();
/** The zoom that fits the whole layout between the insets, never past 1 and never below `fitMinZoom`. */
const wholeZoom = computed(() => {
  const l = layout.value;
  if (l === null) return 1;
  const availW = Math.max(
    room.value - CANVAS_INSETS.left - CANVAS_INSETS.right,
    1,
  );
  return Math.max(
    props.fitMinZoom ?? 0,
    Math.min(1, availW / Math.max(l.width, 1)),
  );
});
/** The height at which the minimap, in the bottom right corner, covers none of the nodes of the first view (at `zoom`, from the top left). */
function minimapNeed(l: CanvasLayout<N, E>, zoom: number): number {
  const from = room.value - MINIMAP.width - MINIMAP.margin;
  let bottom = 0;
  for (const p of l.nodes) {
    const at = absolute(p);
    const x0 = CANVAS_INSETS.left + at.x * zoom;
    if (x0 + p.width * zoom <= from || x0 >= room.value) continue;
    bottom = Math.max(bottom, CANVAS_INSETS.top + (at.y + p.height) * zoom);
  }
  return Math.ceil(bottom + MINIMAP.clear + MINIMAP.height + MINIMAP.margin);
}
/** With a `height` range: the height of the content at its fit zoom, held between the least height and the share of the window. */
const ownHeight = computed(() => {
  const l = layout.value;
  const range = props.height;
  if (l === null || range === undefined) return null;
  const availW = Math.max(
    room.value - CANVAS_INSETS.left - CANVAS_INSETS.right,
    1,
  );
  const content =
    Math.ceil(l.height * wholeZoom.value) +
    CANVAS_INSETS.top +
    CANVAS_INSETS.bottom;
  // A graph wider than the box is panned and has a minimap in the corner: the box is as tall as it
  // takes for the nodes under the minimap to end above it, and no taller.
  const needed =
    props.minimap && l.width * wholeZoom.value > availW + 1
      ? minimapNeed(l, wholeZoom.value)
      : 0;
  // A graph read top to bottom (a phone) takes the room it needs: the page scrolls past it.
  const most =
    l.orientation === "vertical"
      ? Number.POSITIVE_INFINITY
      : Math.max(range.min, windowHeight.value * range.maxViewport);
  return Math.round(Math.min(most, Math.max(range.min, content, needed)));
});
/**
 * The viewport that shows the graph: it fits between the insets (the zoom buttons) or, when that would be smaller than `fitMinZoom`, starts at that zoom from the top left.
 * `whole`: the whole graph, whatever the zoom (the fit button) ignores `fitMinZoom` and shows the whole graph.
 */
function viewportOf(whole: boolean): { x: number; y: number; zoom: number } {
  const l = layout.value;
  if (l === null) return { x: 0, y: 0, zoom: 1 };
  const h = roomHeight.value > 0 ? roomHeight.value : DEFAULT_MIN_HEIGHT;
  const availW = Math.max(
    room.value - CANVAS_INSETS.left - CANVAS_INSETS.right,
    1,
  );
  const availH = Math.max(h - CANVAS_INSETS.top - CANVAS_INSETS.bottom, 1);
  const fit = Math.min(
    1,
    availW / Math.max(l.width, 1),
    availH / Math.max(l.height, 1),
  );
  const min = props.fitMinZoom;
  if (!whole && min !== undefined && roomHeight.value > 0 && fit < min) {
    return { x: CANVAS_INSETS.left, y: CANVAS_INSETS.top, zoom: min };
  }
  return {
    x: CANVAS_INSETS.left + (availW - l.width * fit) / 2,
    y: CANVAS_INSETS.top + (availH - l.height * fit) / 2,
    zoom: fit,
  };
}
const fitted = computed(() => viewportOf(false));
/** The viewport now, as the library reports it (the overlay and the minimap follow it). */
const current = ref({ x: 0, y: 0, zoom: 1 });
/** The move of the last fit: a focus waits for it, so the two never cancel each other. */
let fitting: Promise<unknown> = Promise.resolve();
/** Moves the view to `fitted`. `instant`: no slide (the first paint). */
function fit(instant = false, whole = false): void {
  const f = flow.value;
  if (f === null) return;
  const duration = instant || reduced.value ? 0 : CANVAS_MOTION.viewport;
  fitting = f.setViewport(viewportOf(whole), { duration });
}
/** Zoom button: animated like the other viewport moves. */
function zoomBy(step: "in" | "out"): void {
  const options = { duration: reduced.value ? 0 : CANVAS_MOTION.viewport };
  if (step === "in") void flow.value?.zoomIn(options);
  else void flow.value?.zoomOut(options);
}
/** The height settles before the view is fitted again: dragging a panel under the canvas does not move the view each frame. */
const settledHeight = refDebounced(roomHeight, 160);
const sizeKey = computed(
  () =>
    `${layout.value?.width}x${layout.value?.height}@${room.value}x${Math.round(settledHeight.value)}`,
);
/** The whole graph is on screen: a minimap would show nothing the view does not. */
const wholeVisible = computed(() => {
  const l = layout.value;
  if (l === null) return true;
  const view = current.value;
  const slack = 2;
  return (
    view.x >= -slack &&
    view.y >= -slack &&
    view.x + l.width * view.zoom <= room.value + slack &&
    view.y + l.height * view.zoom <= roomHeight.value + slack
  );
});
const showMinimap = computed(() => props.minimap && !wholeVisible.value);
/** The first fits are the first paint: they do not slide. */
let painted = false;
function settle(): void {
  requestAnimationFrame(() => requestAnimationFrame(() => (painted = true)));
}
watch(sizeKey, () => void nextTick(() => fit(!painted)));
// The library is gone with the box: its instance goes too, and `init` brings a new one when the box shows again.
watch(shown, (now) => {
  if (!now) flow.value = null;
});

function onInit(instance: VueFlowInstance): void {
  flow.value = instance;
  current.value = fitted.value;
  settle();
  void nextTick(() => {
    // The drawn edges are not read out (each edge has its own svg, the pressable ones are buttons
    // in the label layer, outside this one).
    root.value
      ?.querySelector(".vue-flow__edges")
      ?.setAttribute("aria-hidden", "true");
  });
}

/** How deep each node sits in its containers (0: top level). */
const depthOf = computed(() => {
  const all = layout.value?.nodes ?? [];
  const parent = new Map(all.map((p) => [p.node.id, p.parent]));
  const rank = (id: string): number => {
    let depth = 0;
    // A hand-made layout with a parent cycle ends at the size of the graph.
    for (
      let c = parent.get(id);
      c !== undefined && depth <= all.length;
      c = parent.get(c)
    )
      depth++;
    return depth;
  };
  return new Map(all.map((p) => [p.node.id, rank(p.node.id)]));
});
const sorted = computed<PlacedNode<N>[]>(() => {
  // A container comes before the nodes in it.
  const all = layout.value?.nodes ?? [];
  const depth = depthOf.value;
  return all
    .map((p, i) => ({ p, i, r: depth.get(p.node.id) ?? 0 }))
    .sort((a, b) => a.r - b.r || a.i - b.i)
    .map((x) => x.p);
});
const placedById = computed(
  () => new Map(sorted.value.map((p) => [p.node.id, p])),
);
/** Nodes that came with the last layout, not the first: they fade and scale in. */
const known = new Set<string>();
const fresh = ref<ReadonlySet<string>>(new Set());
watch(
  sorted,
  (all) => {
    const ids = all.map((p) => p.node.id);
    fresh.value =
      known.size === 0
        ? new Set()
        : new Set(ids.filter((id) => !known.has(id)));
    known.clear();
    for (const id of ids) known.add(id);
  },
  { flush: "sync" },
);
const edgeById = computed(
  () => new Map((layout.value?.edges ?? []).map((e) => [e.edge.id, e])),
);
const orientation = computed(() => layout.value?.orientation ?? "horizontal");
const vertical = computed(() => orientation.value === "vertical");

/** The library definition of an element that did not change since the last layout is the same object: the library then leaves it alone (a drop moves a few nodes of many). */
function reusing<T extends object>(): (
  id: string,
  signature: string,
  make: () => T,
) => T {
  const kept = new Map<string, { signature: string; value: T }>();
  return (id, signature, make) => {
    const known = kept.get(id);
    if (known?.signature === signature) return known.value;
    const value = make();
    kept.set(id, { signature, value });
    return value;
  };
}
/** Where the boxes being dragged are, until the drop gives the layout their place. */
const carried = shallowRef<ReadonlyMap<string, { x: number; y: number }>>(
  new Map(),
);
const nodeOf = reusing<Node>();
const edgeOf = reusing<Edge>();
const nodes = computed<Node[]>(() =>
  sorted.value.map((p) => {
    const at = carried.value.get(p.node.id) ?? { x: p.x, y: p.y };
    return nodeOf(
      p.node.id,
      `${at.x},${at.y},${p.width},${p.height},${p.parent ?? ""},${props.draggable},${zOf(p.node.id)},${layout.value?.width},${layout.value?.height}`,
      () => ({
        id: p.node.id,
        type: "canvas",
        position: at,
        data: {},
        parentId: p.parent,
        style: { width: `${p.width}px`, height: `${p.height}px` },
        draggable: props.draggable,
        // A box stays inside its container, a top-level one inside the canvas.
        extent:
          p.parent === undefined
            ? [
                [0, 0],
                [layout.value?.width ?? 0, layout.value?.height ?? 0],
              ]
            : "parent",
        zIndex: zOf(p.node.id),
        selectable: false,
        focusable: false,
        connectable: false,
        // The box is the real control: no library role description on its wrapper.
        domAttributes: { "aria-roledescription": undefined },
      }),
    );
  }),
);
const edges = computed<Edge[]>(() =>
  (layout.value?.edges ?? []).map((e) =>
    edgeOf(e.edge.id, `${e.edge.from}\0${e.edge.to}`, () => ({
      id: e.edge.id,
      // The stacking of an edge is its own (see `z-index-mode`): a raised card does not lift it.
      zIndex: Math.max(
        depthOf.value.get(e.edge.from) ?? 0,
        depthOf.value.get(e.edge.to) ?? 0,
      ),
      type: "canvas",
      source: e.edge.from,
      target: e.edge.to,
      selectable: false,
      focusable: false,
      // The control of a pressable edge is its own button; the drawn line is not read out.
      domAttributes: {
        "aria-hidden": "true",
        "aria-roledescription": undefined,
      },
    })),
  ),
);

/** Ids of the nodes being dragged and of everything inside them: the edges that end at one are drawn the cheap way until the drop. */
const dragging = shallowRef<ReadonlySet<string>>(new Set());
/** Edges just re-routed by a drop: they fade in. */
const settled = shallowRef<ReadonlySet<string>>(new Set());
/** The z-index of a raised card: over the cards of its level (their depth is below 3), under the label layer. */
const zOf = (id: string): number | undefined => {
  const order = raised.value.get(id);
  return order === undefined
    ? undefined
    : Math.min(2 + order, 9) + (depthOf.value.get(id) ?? 0);
};
/** Cards the reader moved (not containers: one over a card would hide it), each with the order of its last grab: they are drawn above the other cards. */
const raised = shallowRef<ReadonlyMap<string, number>>(new Map());
watch(
  () => props.moved,
  (moved) => {
    if (!moved) raised.value = new Map();
  },
);
let settleTimer: ReturnType<typeof setTimeout> | undefined;
onBeforeUnmount(() => clearTimeout(settleTimer));
function onDragStart({ nodes: grabbed }: NodeDragEvent): void {
  const inside = new Set<string>();
  const add = (id: string): void => {
    inside.add(id);
    for (const p of sorted.value) if (p.parent === id) add(p.node.id);
  };
  for (const n of grabbed) add(n.id);
  dragging.value = inside;
  held = document.activeElement?.getAttribute("data-node-id") ?? null;
  const top = Math.max(0, ...raised.value.values());
  raised.value = new Map([
    ...raised.value,
    ...grabbed
      .filter((n) => !sorted.value.some((p) => p.parent === n.id))
      .map((n, i): [string, number] => [n.id, top + 1 + i]),
  ]);
  moving.value = true;
}
function onDragStop({ nodes: grabbed }: NodeDragEvent): void {
  dropped = true;
  void nextTick(() => {
    dropped = false;
    carried.value = new Map();
    // The library draws a moved node again and the focus falls to the page: the card that had it gets it back.
    if (held !== null) {
      root.value
        ?.querySelector<HTMLElement>(`[data-node-id="${CSS.escape(held)}"]`)
        ?.focus({ preventScroll: true });
    }
    held = null;
  });
  dragging.value = new Set();
  moving.value = false;
  // A drop that left every box where it was (a press, a jitter) is not a move: no Reset, no new layout.
  const places = grabbed
    .filter((n) => {
      const at = placedById.value.get(n.id);
      return (
        at === undefined ||
        Math.abs(at.x - n.position.x) >= 1 ||
        Math.abs(at.y - n.position.y) >= 1
      );
    })
    .map((n) => ({ id: n.id, x: n.position.x, y: n.position.y }));
  if (places.length > 0) emit("move", places);
}
/** The edge as it is drawn now: without its route while one of its ends is dragged (the canvas draws a line between the two nodes as they are). */
function drawn(p: PlacedEdge<E>): PlacedEdge<E> {
  const { edge, column } = p;
  return dragging.value.has(edge.from) || dragging.value.has(edge.to)
    ? { edge, column }
    : p;
}
function drawnById(id: string): PlacedEdge<E> | undefined {
  const p = edgeById.value.get(id);
  return p === undefined ? undefined : drawn(p);
}
/** The edges whose route a new layout changed fade in (those that a drop routed again). */
let dropped = false;
/** The id of the node that had the focus when a drag began. */
let held: string | null = null;
watch(layout, (now, before) => {
  if (!dropped || now == null || before == null) return;
  dropped = false;
  const was = new Map(before.edges.map((e) => [e.edge.id, e.d]));
  settled.value = new Set(
    now.edges
      .filter((e) => was.has(e.edge.id) && was.get(e.edge.id) !== e.d)
      .map((e) => e.edge.id),
  );
  clearTimeout(settleTimer);
  settleTimer = setTimeout(() => (settled.value = new Set()), 250);
});
function reset(): void {
  emit("resetLayout");
  // The reset button goes away: the focus moves to the fit button, next to it.
  void nextTick(() => {
    fit();
    root.value
      ?.querySelector<HTMLElement>('[data-testid="graph-fit"]')
      ?.focus();
  });
}

/** The nodes are the layout's, so the library applies nothing itself: while a box is dragged it moves with the pointer here, and the drop gives the layout the last place. */
function onNodesChange(changes: NodeChangeset): void {
  const next = new Map(carried.value);
  for (const c of changes.getByType("position")) {
    if (c.position !== undefined) next.set(c.id, c.position);
  }
  carried.value = next;
}

/** The hint about the wheel: shown the first time the plain wheel is used over a graph that lets the page scroll. */
const hint = ref(false);
let hinted = false;
let hintTimer: ReturnType<typeof setTimeout> | undefined;
onBeforeUnmount(() => clearTimeout(hintTimer));
function onWheel(e: WheelEvent): void {
  if (!props.scrollsPage || hinted || e.ctrlKey || e.metaKey) return;
  hinted = true;
  hint.value = true;
  hintTimer = setTimeout(() => (hint.value = false), HINT_MS);
}

/** The edge is on the highlighted path. */
const lit = (id: string): boolean => props.highlight?.edges.has(id) === true;
const dimmed = (id: string, kind: "nodes" | "edges"): boolean =>
  props.highlight !== null && !props.highlight[kind].has(id);

/** The key of a pressable edge in the roving model; a node's key is its id. */
const EDGE_KEY = "edge\0";
const edgeKeyOf = (id: string): string => `${EDGE_KEY}${id}`;

/** Top-left of a node in canvas pixels: its own and those of its containers. */
function absolute(p: PlacedNode<N>): { x: number; y: number } {
  let x = p.x;
  let y = p.y;
  let up = p.parent === undefined ? undefined : placedById.value.get(p.parent);
  // A hand-made layout with a parent cycle ends at the size of the graph.
  for (let n = 0; up !== undefined && n <= sorted.value.length; n++) {
    x += up.x;
    y += up.y;
    up = up.parent === undefined ? undefined : placedById.value.get(up.parent);
  }
  return { x, y };
}
const absoluteById = computed(
  () => new Map(sorted.value.map((p) => [p.node.id, absolute(p)])),
);

/** What the keys move between: the nodes (their centres) and, when pressable, the edges (their middles). */
interface Stop {
  key: string;
  x: number;
  y: number;
}
const stops = computed<Stop[]>(() => {
  const out: Stop[] = [];
  for (const p of sorted.value) {
    const at = absoluteById.value.get(p.node.id);
    if (at) {
      out.push({
        key: p.node.id,
        x: at.x + p.width / 2,
        y: at.y + p.height / 2,
      });
    }
  }
  if (!props.edgesPressable) return out;
  const centre = new Map(out.map((t) => [t.key, t]));
  const pressable = (layout.value?.edges ?? []).filter((e) =>
    edgePressable(e.edge),
  );
  for (const e of pressable) {
    const source = centre.get(e.edge.from);
    const target = centre.get(e.edge.to);
    const x =
      e.mx ?? (source && target ? (source.x + target.x) / 2 : undefined);
    const y =
      e.my ?? (source && target ? (source.y + target.y) / 2 : undefined);
    if (x !== undefined && y !== undefined) {
      out.push({
        key: edgeKeyOf(e.edge.id),
        x,
        y,
      });
    }
  }
  return out;
});
const stopByKey = computed(() => new Map(stops.value.map((t) => [t.key, t])));

/** One tab stop for the whole graph (roving tabindex); the arrow keys move between nodes and pressable edges. */
const active = ref<string | null>(null);
const activeKey = computed(() =>
  active.value !== null && stopByKey.value.has(active.value)
    ? active.value
    : (sorted.value[0]?.node.id ?? null),
);
/** The tabindex of a stop: 0 for the one that holds the single tab stop. */
const tabOf = (key: string): number => (key === activeKey.value ? 0 : -1);
/** The control of a stop: a node box or an edge button. */
function elementOf(key: string): HTMLElement | null {
  const attr = key.startsWith(EDGE_KEY)
    ? `button[data-edge-id="${CSS.escape(key.slice(EDGE_KEY.length))}"]`
    : `[data-node-id="${CSS.escape(key)}"]`;
  return root.value?.querySelector<HTMLElement>(attr) ?? null;
}
/** Pans to a stop that is off screen (the focus must not scroll the box itself). */
function reveal(key: string): void {
  const box = root.value?.getBoundingClientRect();
  const at = elementOf(key)?.getBoundingClientRect();
  const stop = stopByKey.value.get(key);
  if (!box || !at || !stop) return;
  const out =
    at.left < box.left ||
    at.right > box.right ||
    at.top < box.top ||
    at.bottom > box.bottom;
  if (out) {
    void flow.value?.setCenter(stop.x, stop.y, {
      zoom: flow.value.getViewport().zoom,
      duration: reduced.value ? 0 : CANVAS_MOTION.viewport,
    });
  }
}
/** True while `focusKey` moves the focus: it reveals the stop itself, after the fit. */
let focusing = false;
async function focusKey(key: string): Promise<void> {
  active.value = key;
  await nextTick();
  await nextTick();
  focusing = true;
  elementOf(key)?.focus({ preventScroll: true });
  focusing = false;
  await fitting;
  reveal(key);
}
/** Moves the focus to the node `id`. */
const focusNode = (id: string): Promise<void> => focusKey(id);
/** Moves the focus to the button of the pressable edge `id`. */
const focusEdge = (id: string): Promise<void> => focusKey(edgeKeyOf(id));
defineExpose({ focusNode, focusEdge, fit: (): void => fit() });

const DIRECTIONS: Record<string, [number, number]> = {
  ArrowRight: [1, 0],
  ArrowLeft: [-1, 0],
  ArrowDown: [0, 1],
  ArrowUp: [0, -1],
};
/** The nearest stop in the direction of the key, favouring the one in line with the current. */
function neighbour(from: Stop, [dx, dy]: [number, number]): string | null {
  let best: string | null = null;
  let bestScore = Infinity;
  for (const t of stops.value) {
    const ax = t.x - from.x;
    const ay = t.y - from.y;
    const along = ax * dx + ay * dy;
    const across = Math.abs(ax * dy) + Math.abs(ay * dx);
    const score = along + 2 * across;
    if (t.key !== from.key && along > 1 && score < bestScore) {
      best = t.key;
      bestScore = score;
    }
  }
  return best;
}
function onKey(e: KeyboardEvent): void {
  // The overlay is a panel of its own: its keys are not the graph's.
  if (e.target instanceof Element && e.target.closest(".fc-overlay")) return;
  const all = sorted.value;
  const here =
    activeKey.value === null ? undefined : stopByKey.value.get(activeKey.value);
  let next: string | null | undefined = null;
  if (e.key === "Home") next = all[0]?.node.id;
  else if (e.key === "End") next = all.at(-1)?.node.id;
  else if (here !== undefined && e.key in DIRECTIONS) {
    next = neighbour(here, DIRECTIONS[e.key] ?? [0, 0]);
  }
  if (next === null || next === undefined) return;
  e.preventDefault();
  void focusKey(next);
}

/** The length of an edge, for the draw-in of the entrance: short edges take the whole time too. */
const measured = new WeakMap<SVGPathElement, string>();
function measure(el: unknown): void {
  if (!(el instanceof SVGPathElement)) return;
  // The ref runs on every render; a path is measured again only when its shape changed.
  const d = el.getAttribute("d") ?? "";
  if (measured.get(el) === d) return;
  measured.set(el, d);
  el.style.setProperty("--len", String(Math.ceil(el.getTotalLength())));
}

/** The line of an edge: the route the model gave, else a curve between the two nodes (a step line while one end is dragged). */
function lineOf(
  p: PlacedEdge<E>,
  positions: Parameters<typeof getBezierPath>[0],
): string {
  if (p.d !== undefined) return p.d;
  const grabbed =
    dragging.value.has(p.edge.from) || dragging.value.has(p.edge.to);
  return (grabbed ? getSmoothStepPath : getBezierPath)(positions)[0];
}

/** Tab or a click puts the focus on a stop out of view: the box never scrolls itself, the canvas pans to it. */
function onFocusIn(e: FocusEvent): void {
  const el = root.value;
  if (el === null) return;
  el.scrollLeft = 0;
  el.scrollTop = 0;
  if (!(e.target instanceof HTMLElement)) return;
  const edge = e.target.closest<HTMLElement>("button[data-edge-id]")?.dataset
    .edgeId;
  const node = e.target.closest<HTMLElement>("[data-node-id]")?.dataset.nodeId;
  const key = edge === undefined ? node : edgeKeyOf(edge);
  if (key === undefined) return;
  active.value = key;
  if (!focusing) reveal(key);
}

/** Accessible name of a pressable edge: the owner's, else its label, else the two nodes it joins. */
function edgeName(edge: E): string {
  if (props.edgeLabelOf) return props.edgeLabelOf(edge);
  const name = (id: string): string =>
    placedById.value.get(id)?.node.aria ?? id;
  const ends = `${name(edge.from)} to ${name(edge.to)}`;
  return edge.label === null ? ends : `${edge.label}: ${ends}`;
}

/** The point of the edge the overlay hangs from, in canvas pixels (the middle of the edge, where its button is). */
const overlayAnchor = computed(() => {
  const id = props.overlayEdge;
  const e = id === null ? undefined : edgeById.value.get(id);
  const stop = id === null ? undefined : stopByKey.value.get(edgeKeyOf(id));
  return e === undefined || stop === undefined
    ? null
    : { edge: e.edge, ...stop };
});
const overlayBox = ref<HTMLElement | null>(null);
const { width: overlayW, height: overlayH } = useElementSize(overlayBox);
/** Half the width of an edge button: the side placements start past it, so the overlay never covers its anchor. */
const OVERLAY_SIDE = 56;
interface Spot {
  left: number;
  top: number;
  maxHeight: number;
}
/** Area of the cards of the graph (at screen scale) that a box of `w` x `h` at `at` covers. */
function coveredBy(at: Spot, w: number, h: number): number {
  const view = current.value;
  const hh = Math.min(h, at.maxHeight);
  let area = 0;
  for (const p of sorted.value) {
    const abs = absoluteById.value.get(p.node.id);
    if (p.container || abs === undefined) continue;
    const x = view.x + abs.x * view.zoom;
    const y = view.y + abs.y * view.zoom;
    const dx =
      Math.min(at.left + w, x + p.width * view.zoom) - Math.max(at.left, x);
    const dy =
      Math.min(at.top + hh, y + p.height * view.zoom) - Math.max(at.top, y);
    if (dx > 0 && dy > 0) area += dx * dy;
  }
  return area;
}
/** The places the overlay (`w` x `h`) may take around its anchor at (`sx`, `sy`): below, above, right and left of it, inside the canvas. */
function overlaySpots(sx: number, sy: number, w: number, h: number): Spot[] {
  const bottom = roomHeight.value - CANVAS_INSETS.bottom;
  const across = (x: number): number =>
    Math.min(
      Math.max(x, OVERLAY_MARGIN),
      Math.max(room.value - w - OVERLAY_MARGIN, OVERLAY_MARGIN),
    );
  const tall = bottom - OVERLAY_MARGIN;
  const middle = Math.min(
    Math.max(sy - h / 2, OVERLAY_MARGIN),
    Math.max(bottom - Math.min(h, tall), OVERLAY_MARGIN),
  );
  const roomAbove = sy - OVERLAY_GAP - OVERLAY_MARGIN;
  const spots: Spot[] = [
    {
      left: across(sx - w / 2),
      top: sy + OVERLAY_GAP,
      maxHeight: bottom - sy - OVERLAY_GAP,
    },
    {
      left: across(sx - w / 2),
      top: Math.max(sy - OVERLAY_GAP - Math.min(h, roomAbove), OVERLAY_MARGIN),
      maxHeight: roomAbove,
    },
    { left: across(sx + OVERLAY_SIDE), top: middle, maxHeight: tall },
    { left: across(sx - OVERLAY_SIDE - w), top: middle, maxHeight: tall },
  ];
  // A spot the canvas pushed back over the anchor, or with no room to read, is no spot.
  const clear = (c: Spot): boolean =>
    c.maxHeight >= 120 &&
    (c.top >= sy + OVERLAY_GAP / 2 ||
      c.top + Math.min(h, c.maxHeight) <= sy - OVERLAY_GAP / 2 ||
      c.left >= sx + OVERLAY_SIDE ||
      c.left + w <= sx - OVERLAY_SIDE);
  return spots.filter(clear);
}
/** The overlay takes the side of its anchor where it covers the fewest cards; it never covers its anchor, and scrolls when the room is short. */
const overlayStyle = computed(() => {
  const anchor = overlayAnchor.value;
  if (anchor === null) return {};
  const view = current.value;
  const sx = view.x + anchor.x * view.zoom;
  const sy = view.y + anchor.y * view.zoom;
  const w = overlayW.value;
  const h = overlayH.value;
  const cost = (c: Spot): number =>
    coveredBy(c, w, h) + Math.max(0, h - c.maxHeight) * w;
  const ranked = overlaySpots(sx, sy, w, h).sort((p, q) => cost(p) - cost(q));
  const best = ranked[0] ?? {
    left: Math.max(sx - w / 2, OVERLAY_MARGIN),
    top: sy + OVERLAY_GAP,
    maxHeight: 120,
  };
  const visibility: "visible" | "hidden" = w > 0 ? "visible" : "hidden";
  return {
    transform: `translate(${best.left}px, ${best.top}px)`,
    maxHeight: `${Math.max(best.maxHeight, 120)}px`,
    visibility,
  };
});

/** The arrowhead of an edge: a chevron at the target end, along the last stretch of the line. */
function arrowPath(
  p: { arrow?: { x: number; y: number; dx: number; dy: number } },
  fallback: { x: number; y: number },
): string {
  const a = p.arrow ?? {
    ...fallback,
    dx: vertical.value ? 0 : 1,
    dy: vertical.value ? 1 : 0,
  };
  const bx = a.x - a.dx * ARROW;
  const by = a.y - a.dy * ARROW;
  const wing = ARROW * 0.6;
  return `M${bx - a.dy * wing} ${by + a.dx * wing} L${a.x} ${a.y} L${bx + a.dy * wing} ${by - a.dx * wing}`;
}

/** The minimap colours come from the theme (see the style block). */
const MINIMAP_NODE_CLASS = (n: Node): string =>
  placedById.value.get(n.id)?.container ? "fc-mini-container" : "fc-mini-node";
</script>

<template>
  <div
    v-if="layout || !mounted"
    ref="root"
    :class="[
      'fc-root relative overflow-hidden rounded-lg border border-border bg-card',
      scrollsPage ? 'fc-scrolls-page' : '',
      ownHeight === null ? 'h-full' : '',
      moving ? 'fc-moving' : '',
    ]"
    :style="[
      vars,
      { '--fc-dotted-dash': DOTTED_DASH },
      ownHeight === null
        ? { minHeight: `${DEFAULT_MIN_HEIGHT}px` }
        : { height: `${ownHeight}px` },
    ]"
    role="group"
    :aria-label="label"
    :data-testid="testid"
    @keydown="onKey"
    @focusin="onFocusIn"
    @wheel.passive="onWheel"
  >
    <VueFlow
      v-if="layout && shown"
      :nodes="nodes"
      :edges="edges"
      :default-viewport="fitted"
      :min-zoom="MIN_ZOOM"
      :max-zoom="MAX_ZOOM"
      :nodes-draggable="draggable"
      :node-drag-threshold="DRAG_THRESHOLD"
      :nodes-connectable="false"
      :elements-selectable="false"
      :nodes-focusable="false"
      :edges-focusable="false"
      :disable-keyboard-a11y="true"
      :auto-pan-on-node-focus="false"
      :zoom-on-scroll="false"
      :zoom-on-double-click="false"
      :zoom-activation-key-code="['Control', 'Meta']"
      :pan-activation-key-code="null"
      :selection-key-code="null"
      :multi-selection-key-code="null"
      :delete-key-code="null"
      :pan-on-scroll="!scrollsPage"
      :prevent-scrolling="!scrollsPage"
      :pro-options="PRO_OPTIONS"
      z-index-mode="manual"
      class="fc-flow"
      @init="onInit"
      @viewport-change="current = $event"
      @pane-click="$emit('pressPane')"
      @move-start="moving = true"
      @move-end="moving = false"
      @node-drag-start="onDragStart"
      @node-drag-stop="onDragStop"
      @nodes-change="onNodesChange"
    >
      <Background v-if="background" :gap="20" :size="1.5" />
      <MiniMap
        v-if="showMinimap"
        pannable
        zoomable
        :width="MINIMAP.width"
        :height="MINIMAP.height"
        :node-class-name="MINIMAP_NODE_CLASS"
        aria-label="Minimap"
      />
      <Controls
        v-if="controls"
        :show-zoom="false"
        :show-fit-view="false"
        :show-interactive="false"
        position="bottom-left"
      >
        <ControlButton
          title="Zoom in"
          aria-label="Zoom in"
          @click="zoomBy('in')"
        >
          <Plus aria-hidden="true" />
        </ControlButton>
        <ControlButton
          title="Zoom out"
          aria-label="Zoom out"
          @click="zoomBy('out')"
        >
          <Minus aria-hidden="true" />
        </ControlButton>
        <ControlButton
          title="Fit to view"
          aria-label="Fit to view"
          data-testid="graph-fit"
          @click="fit(false, true)"
        >
          <Maximize aria-hidden="true" />
        </ControlButton>
        <ControlButton
          v-if="draggable && moved"
          title="Reset layout"
          aria-label="Reset layout"
          data-testid="graph-reset-layout"
          @click="reset()"
        >
          <RotateCcw aria-hidden="true" />
        </ControlButton>
      </Controls>

      <template #node-canvas="{ id }">
        <template v-for="p in [placedById.get(id)]" :key="p?.node.id">
          <template v-if="p">
            <Handle
              type="target"
              :position="vertical ? Position.Top : Position.Left"
              class="fc-handle"
            />
            <component
              :is="TAGS[tagOf(p.node)]"
              :to="hrefOf?.(p.node)"
              :type="
                hrefOf?.(p.node) === undefined && pressable(p.node)
                  ? 'button'
                  : undefined
              "
              :tabindex="tabOf(p.node.id)"
              :role="pressable(p.node) ? undefined : 'img'"
              :data-node-id="p.node.id"
              :aria-label="p.node.aria"
              :aria-expanded="expandedOf?.(p.node)"
              :title="p.node.title"
              :class="[
                'fc-node flex size-full flex-col justify-center gap-0.5 rounded-md border px-2 text-left outline-none focus-visible:ring-3 focus-visible:ring-ring/50',
                p.container
                  ? 'fc-container items-stretch justify-start bg-card/40 py-1.5'
                  : 'bg-card',
                look(p.node),
                pressable(p.node) ? 'cursor-pointer hover:bg-accent/30' : '',
                dimmed(p.node.id, 'nodes') ? 'opacity-60' : '',
                fresh.has(p.node.id) ? 'fc-appear' : '',
              ]"
              :style="{ '--c': p.column, '--i': Math.min(p.index, 10) }"
              data-testid="graph-node"
              :data-kind="p.node.kind"
              :data-state="p.node.state"
              :data-ref="p.node.ref ?? undefined"
              :data-container="p.container ? 'true' : undefined"
              :data-dim="dimmed(p.node.id, 'nodes') ? 'true' : undefined"
              v-bind="nodeAttrs?.(p.node)"
              @click="hrefOf?.(p.node) === undefined && $emit('press', p.node)"
            >
              <slot
                name="node"
                :node="p.node"
                :container="p.container === true"
              />
            </component>
            <Handle
              type="source"
              :position="vertical ? Position.Bottom : Position.Right"
              class="fc-handle"
            />
          </template>
        </template>
      </template>

      <template
        #edge-canvas="{
          id,
          sourceX,
          sourceY,
          targetX,
          targetY,
          sourcePosition,
          targetPosition,
        }"
      >
        <template v-for="p in [drawnById(id)]" :key="p?.edge.id">
          <template v-if="p">
            <path
              v-if="edgePressable(p.edge)"
              :d="
                lineOf(p, {
                  sourceX,
                  sourceY,
                  targetX,
                  targetY,
                  sourcePosition,
                  targetPosition,
                })
              "
              fill="none"
              stroke="transparent"
              stroke-width="14"
              class="fc-hit cursor-pointer"
              style="pointer-events: stroke"
              data-testid="graph-edge-hit"
              @click="$emit('pressEdge', p.edge)"
            />
            <path
              :ref="measure"
              :d="
                lineOf(p, {
                  sourceX,
                  sourceY,
                  targetX,
                  targetY,
                  sourcePosition,
                  targetPosition,
                })
              "
              fill="none"
              stroke-width="2"
              :class="[
                'fc-edge',
                edgeClass(p.edge),
                p.edge.dotted ? 'fc-dotted' : '',
                dimmed(p.edge.id, 'edges') ? 'opacity-35' : '',
                lit(p.edge.id) ? 'fc-lit' : '',
                fresh.has(p.edge.to) ||
                fresh.has(p.edge.from) ||
                settled.has(p.edge.id)
                  ? 'fc-appear-fade'
                  : '',
              ]"
              :style="{ '--c': p.column }"
              data-testid="graph-edge"
              :data-from="p.edge.from"
              :data-to="p.edge.to"
              :data-dim="dimmed(p.edge.id, 'edges') ? 'true' : undefined"
              v-bind="edgeAttrs?.(p.edge)"
            />
            <path
              v-if="arrows"
              :d="arrowPath(p, { x: targetX, y: targetY })"
              fill="none"
              :class="[
                'fc-arrow',
                edgeClass(p.edge),
                dimmed(p.edge.id, 'edges') ? 'opacity-35' : '',
                lit(p.edge.id) ? 'fc-lit' : '',
              ]"
              data-testid="graph-arrow"
              :data-from="p.edge.from"
              :data-to="p.edge.to"
            />
            <EdgeLabelRenderer
              v-if="p.edge.label !== null || edgePressable(p.edge)"
            >
              <component
                :is="edgePressable(p.edge) ? 'button' : 'span'"
                :type="edgePressable(p.edge) ? 'button' : undefined"
                :class="[
                  'fc-label absolute rounded bg-card text-xs whitespace-nowrap',
                  edgePressable(p.edge)
                    ? 'pointer-events-auto cursor-pointer border border-border outline-none focus-visible:ring-3 focus-visible:ring-ring/50'
                    : 'pointer-events-none',
                  edgePressable(p.edge) && p.edge.label === null
                    ? 'size-3 rounded-full p-0'
                    : 'px-1',
                  labelClass,
                  dimmed(p.edge.id, 'edges') ? 'opacity-70' : '',
                  fresh.has(p.edge.to) ||
                  fresh.has(p.edge.from) ||
                  settled.has(p.edge.id)
                    ? 'fc-appear-fade'
                    : '',
                ]"
                :style="{
                  transform: `translate(-50%, -50%) translate(${
                    p.mx ?? (sourceX + targetX) / 2
                  }px, ${p.my ?? (sourceY + targetY) / 2}px)`,
                  '--c': p.column,
                }"
                :aria-label="
                  edgePressable(p.edge) ? edgeName(p.edge) : undefined
                "
                :aria-expanded="
                  edgePressable(p.edge) ? edgeExpandedOf?.(p.edge) : undefined
                "
                :tabindex="
                  edgePressable(p.edge)
                    ? tabOf(edgeKeyOf(p.edge.id))
                    : undefined
                "
                :data-edge-id="edgePressable(p.edge) ? p.edge.id : undefined"
                :aria-hidden="edgePressable(p.edge) ? undefined : 'true'"
                :data-testid="
                  p.edge.label === null
                    ? 'graph-edge-button'
                    : 'graph-edge-label'
                "
                @click="edgePressable(p.edge) && $emit('pressEdge', p.edge)"
                >{{ p.edge.label }}</component
              >
            </EdgeLabelRenderer>
          </template>
        </template>
      </template>
    </VueFlow>
    <p
      v-if="hint"
      class="rv-in pointer-events-none absolute top-2 left-1/2 z-20 -translate-x-1/2 rounded-md border border-border bg-popover px-2.5 py-1 text-xs text-popover-foreground shadow-sm"
      aria-hidden="true"
      data-testid="graph-zoom-hint"
    >
      Hold Ctrl or ⌘ and scroll to zoom
    </p>
    <div
      v-if="overlayAnchor"
      ref="overlayBox"
      class="fc-overlay rv-in absolute top-0 left-0 z-20 flex flex-col"
      :style="overlayStyle"
      data-testid="graph-overlay"
    >
      <slot name="overlay" :edge="overlayAnchor.edge" />
    </div>
  </div>
</template>

<style>
/* The library's own look is replaced by the theme tokens of the app: its default colours are neutral greys that do not match the app's surfaces. */
.fc-root {
  --xy-background-color: transparent;
  --xy-background-pattern-color: color-mix(
    in srgb,
    var(--muted-foreground) 30%,
    transparent
  );
}
.fc-root .vue-flow {
  background: transparent;
}
.fc-root .vue-flow__pane {
  cursor: grab;
}
/* Inside a page a vertical swipe on the canvas scrolls the page; a sideways swipe and a pinch move the canvas. */
.fc-root.fc-scrolls-page .vue-flow__pane {
  touch-action: pan-y !important;
}
.fc-root .vue-flow__pane.dragging {
  cursor: grabbing;
}
/* The graph library turns pointer events off for nodes it does not drag or select; ours are the real controls. */
.fc-root .fc-node {
  pointer-events: auto;
}
/* A container lets the pointer through its empty body (to pan the canvas); its header content stays live. */
.fc-root .fc-container {
  pointer-events: none;
}
.fc-root .fc-container > * {
  pointer-events: auto;
}
.fc-root .fc-handle {
  opacity: 0;
  pointer-events: none;
}
.fc-root .fc-edge {
  stroke-linecap: butt;
}
/* The arrowhead: a chevron in the colour of its edge, not dashed, a little thicker while the edge is lit. */
.fc-root .fc-arrow {
  stroke-width: 2;
  stroke-linecap: round;
  stroke-linejoin: round;
  pointer-events: none;
  transition: opacity var(--fc-highlight) ease-out;
}
.fc-root .fc-arrow.fc-lit {
  stroke-width: 3;
}
/* The labels sit above every edge: the library draws the edges of nested nodes at z-index 2, and a label under its line is struck through and cannot be pressed. */
.fc-root .vue-flow__edgelabel-renderer {
  z-index: 10;
}
.fc-root .fc-edge.fc-dotted {
  stroke-dasharray: var(--fc-dotted-dash);
  stroke-linecap: round;
}
.fc-root .fc-container {
  border-style: dashed;
}

.fc-root .vue-flow__controls {
  box-shadow: none;
  border: 1px solid var(--border);
  border-radius: var(--radius-md, 0.5rem);
  overflow: hidden;
}
.fc-root .vue-flow__controls-button {
  background: var(--card);
  border-bottom: 1px solid var(--border);
  color: var(--foreground);
  fill: currentColor;
}
.fc-root .vue-flow__controls-button svg {
  fill: none;
}
.fc-root .vue-flow__controls-button:hover {
  background: var(--accent);
}
.fc-root .vue-flow__controls-button:focus-visible {
  outline: 2px solid var(--ring);
  outline-offset: -2px;
}
.fc-root .vue-flow__minimap {
  background: var(--card);
  border: 1px solid var(--border);
  border-radius: var(--radius-md, 0.5rem);
  overflow: hidden;
}
.fc-root .vue-flow__minimap-mask {
  fill: color-mix(in srgb, var(--background) 70%, transparent);
}
.fc-root .vue-flow__minimap-node.fc-mini-node {
  fill: var(--muted-foreground);
  stroke: none;
}
.fc-root .vue-flow__minimap-node.fc-mini-container {
  fill: none;
  stroke: var(--muted-foreground);
  stroke-opacity: 0.6;
  stroke-width: 2;
}

/*
 * Motion. Only opacity, transform, stroke and colour move; never a layout property, and no script
 * runs per frame. The durations are the variables of `lib/canvas-motion.ts`. While the viewport
 * is dragged or zoomed (`fc-moving`) every transition and the moving dash pause, so a big graph
 * stays smooth. No `will-change` is left on the nodes.
 */
.fc-root .fc-node {
  transition:
    opacity var(--fc-highlight) ease-out,
    background-color var(--fc-hover) ease-out,
    border-color var(--fc-hover) ease-out,
    box-shadow var(--fc-hover) ease-out,
    color var(--fc-hover) ease-out;
}
.fc-root .fc-edge {
  transition:
    opacity var(--fc-highlight) ease-out,
    stroke var(--fc-highlight) ease-out,
    stroke-width var(--fc-hover) ease-out;
}
.fc-root .fc-label {
  transition: opacity var(--fc-highlight) ease-out;
}
.fc-root .fc-hit:hover + .fc-edge {
  stroke-width: 3.5;
}
.fc-root .fc-hit ~ .fc-edge {
  pointer-events: none;
}
/* A node that appears after the first layout (a group opens): fade and scale in. */
.fc-root .fc-appear {
  animation: fc-appear var(--fc-appear) ease-out backwards;
}
/* The highlighted path: a thicker line with a slow moving dash, only on these edges. */
.fc-root .fc-edge.fc-lit {
  stroke-width: 3;
  stroke-dasharray: 8 6;
  animation: fc-flow 0.9s linear infinite;
}
.fc-root.fc-moving .fc-node,
.fc-root.fc-moving .fc-edge,
.fc-root.fc-moving .fc-label {
  transition: none;
}
.fc-root.fc-moving .fc-edge.fc-lit {
  animation-play-state: paused;
}

/* A quick entrance for the whole graph (a page that opts in with `fc-enter`): one fade and scale, no stagger. */
.fc-enter .fc-flow {
  animation: fc-enter 0.18s ease-out backwards;
}
@keyframes fc-enter {
  from {
    opacity: 0;
    transform: scale(0.985);
  }
}

/* One entrance on mount, 1.2 s at most: edges draw column by column, nodes fade in, stale pulses once. */
.lg-animating .fc-edge:not(.fc-dotted) {
  stroke-dasharray: var(--len, 2000);
  animation: fc-draw 0.4s ease-out backwards;
  animation-delay: calc(var(--c) * 0.14s);
}
.lg-animating .fc-dotted,
.lg-animating .fc-label {
  animation: fc-fade 0.4s ease-out backwards;
  animation-delay: calc(var(--c) * 0.14s + 0.1s);
}
.lg-animating .fc-node {
  animation: fc-in 0.3s ease-out backwards;
  animation-delay: calc(var(--c) * 0.14s + 0.05s + var(--i) * 0.015s);
}
.lg-animating .fc-node[data-state="stale"] {
  animation:
    fc-in 0.3s ease-out backwards,
    fc-pulse 0.45s ease-out 1;
  animation-delay: calc(var(--c) * 0.14s + 0.05s + var(--i) * 0.015s), 0.7s;
}
@keyframes fc-appear {
  from {
    opacity: 0;
    transform: scale(0.94);
  }
}
/* The edges of a node that appears fade in with it. */
.fc-root .fc-appear-fade {
  animation: fc-fade var(--fc-appear) ease-out backwards;
}
@keyframes fc-flow {
  to {
    stroke-dashoffset: -14;
  }
}
@keyframes fc-draw {
  from {
    stroke-dashoffset: var(--len, 2000);
  }
  to {
    stroke-dashoffset: 0;
  }
}
@keyframes fc-fade {
  from {
    opacity: 0;
  }
}
@keyframes fc-in {
  from {
    opacity: 0;
    transform: translateY(4px);
  }
}
@keyframes fc-pulse {
  40% {
    transform: scale(1.05);
  }
}

/* The durations are 0 through the variables; the animations are off. */
@media (prefers-reduced-motion: reduce) {
  .fc-enter .fc-flow,
  .fc-root .fc-node,
  .fc-root .fc-edge,
  .fc-root .fc-label {
    animation: none !important;
    transition: none !important;
  }
}
</style>
