import { computed, shallowRef, watch, type WatchSource } from "vue";
import type { CanvasEdge, CanvasLayout, CanvasNode } from "@/lib/graph-canvas";

/**
 * The boxes of a graph the reader moved by hand, for any graph on the canvas. `place` lays the graph
 * out for a room; once a box is dropped the layout on screen is kept (no new fold, no new fit) and
 * `move` puts the dropped boxes on it. It starts again from `place` when the reader resets it or
 * when any of `resetOn` changes (a new graph, another way of reading).
 */
export function useMovedLayout<N extends CanvasNode, E extends CanvasEdge>(
  place: (room: number) => CanvasLayout<N, E> | null,
  move: (
    layout: CanvasLayout<N, E>,
    moved: ReadonlyMap<string, { x: number; y: number }>,
  ) => CanvasLayout<N, E>,
  resetOn: WatchSource[],
) {
  const kept = shallowRef<CanvasLayout<N, E> | null>(null);
  /** The room of the last layout the canvas asked for. */
  let lastRoom = 0;
  /** What the canvas draws for `room`: the kept layout, else the graph placed. */
  function build(room: number): CanvasLayout<N, E> | null {
    lastRoom = room;
    return kept.value ?? place(room);
  }
  /** A drop ended: the boxes of this drop go to their new place, on what is on screen. */
  function onMove(places: { id: string; x: number; y: number }[]): void {
    const shown = kept.value ?? place(lastRoom);
    if (shown === null) return;
    kept.value = move(
      shown,
      new Map(places.map((p) => [p.id, { x: p.x, y: p.y }])),
    );
  }
  function reset(): void {
    kept.value = null;
  }
  watch(resetOn, reset);
  return { build, onMove, reset, moved: computed(() => kept.value !== null) };
}
