import { useEventListener } from "@vueuse/core";
import { computed, onMounted, ref, type ComputedRef, type Ref } from "vue";

/** Options of {@link usePanelResize}. */
export interface PanelResizeOptions {
  /** Size of the panel in pixels; the caller persists it. */
  size: Ref<number>;
  /** `y` resizes the height (a horizontal handle), `x` the width. */
  axis: "x" | "y";
  /** Edge of the reference box the panel hangs from: `end` is the bottom or right, `start` the top or left. */
  anchor: "start" | "end";
  /** Smallest size, in pixels. */
  min: number;
  /** Keyboard step, in pixels. */
  step: number;
  /** Room the rest of the layout keeps; the panel cannot take it. */
  reserve: number;
  /** Box whose edge the size is measured from while dragging. */
  reference: () => HTMLElement | null;
  /** Box that bounds the panel; the first with a size is used (defaults to the reference). */
  bound?: () => HTMLElement | null;
  /** Enter key on the handle. */
  onEnter?: () => void;
}

/** Arrow keys that grow and shrink a panel, by `axis-anchor`. */
const ARROWS = {
  "y-end": { grow: "ArrowUp", shrink: "ArrowDown" },
  "y-start": { grow: "ArrowDown", shrink: "ArrowUp" },
  "x-end": { grow: "ArrowLeft", shrink: "ArrowRight" },
  "x-start": { grow: "ArrowRight", shrink: "ArrowLeft" },
} as const;

/** What {@link usePanelResize} returns. */
export interface PanelResize {
  /** Current size, clamped to the limits. */
  shown: ComputedRef<number>;
  /** Biggest size the bounding box allows. */
  ceiling: Ref<number>;
  dragging: Ref<boolean>;
  /** Listeners for the separator element. */
  handlers: {
    pointerdown: (e: PointerEvent) => void;
    pointermove: (e: PointerEvent) => void;
    pointerup: () => void;
    pointercancel: () => void;
    keydown: (e: KeyboardEvent) => void;
  };
}

/**
 * Drag and keyboard logic of a resize handle: pointer capture, a size clamped between `min` and what the
 * bounding box allows, arrows, PageUp/PageDown, Home and End. The caller binds `handlers` to the
 * `role="separator"` element and reads `shown` and `ceiling` for its aria values.
 */
export function usePanelResize(o: PanelResizeOptions): PanelResize {
  const dragging = ref(false);
  /** Biggest the panel can be: what the bounding box has, less the room kept for the rest. */
  const ceiling = ref(900);
  const clamp = (n: number): number =>
    Math.round(Math.min(Math.max(n, o.min), Math.max(o.min, ceiling.value)));
  const shown = computed(() => clamp(o.size.value));

  function measure(): void {
    // A wrapper with `display: contents` has no box: the first ancestor with one bounds the panel.
    let box = (o.bound ?? o.reference)();
    const extent = (el: HTMLElement): number =>
      o.axis === "y" ? el.clientHeight : el.clientWidth;
    while (box !== null && extent(box) === 0) box = box.parentElement;
    if (box) ceiling.value = extent(box) - o.reserve;
  }
  onMounted(measure);
  useEventListener(window, "resize", measure);

  function start(e: PointerEvent): void {
    measure();
    dragging.value = true;
    if (e.currentTarget instanceof HTMLElement)
      e.currentTarget.setPointerCapture(e.pointerId);
  }
  /** Keys that grow and shrink the panel, by axis and anchor. */
  const arrows = ARROWS[`${o.axis}-${o.anchor}`];
  function move(e: PointerEvent): void {
    const box = o.reference();
    if (!dragging.value || box === null) return;
    const r = box.getBoundingClientRect();
    const edges = {
      "y-end": r.bottom,
      "y-start": r.top,
      "x-end": r.right,
      "x-start": r.left,
    };
    const p = o.axis === "y" ? e.clientY : e.clientX;
    const edge = edges[`${o.axis}-${o.anchor}`];
    o.size.value = clamp(o.anchor === "end" ? edge - p : p - edge);
  }
  function end(): void {
    dragging.value = false;
  }
  function key(e: KeyboardEvent): void {
    const delta: Record<string, number> = {
      [arrows.grow]: o.step,
      [arrows.shrink]: -o.step,
      PageUp: 4 * o.step,
      PageDown: -4 * o.step,
    };
    measure();
    if (e.key in delta) o.size.value = clamp(shown.value + (delta[e.key] ?? 0));
    else if (e.key === "Home") o.size.value = clamp(ceiling.value);
    else if (e.key === "End") o.size.value = o.min;
    else if (e.key === "Enter" && o.onEnter) o.onEnter();
    else return;
    e.preventDefault();
  }

  return {
    shown,
    ceiling,
    dragging,
    handlers: {
      pointerdown: start,
      pointermove: move,
      pointerup: end,
      pointercancel: end,
      keydown: key,
    },
  };
}
