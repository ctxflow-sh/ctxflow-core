/** Where the panel hung from an edge of the graph canvas goes. Pure: the canvas gives what it measured. */
import { CANVAS_INSETS } from "@/lib/graph-canvas";

/** Gap the panel keeps from the label it is anchored to, and from the sides of the canvas, in pixels. */
const GAP = 16;
const MARGIN = 8;
/** Half the width of an edge button: the side placements start past it, so the panel never covers its anchor. */
const SIDE = 56;
/** The least height a panel gets; a spot with less room is not used. */
const MIN_HEIGHT = 120;

interface Point {
  x: number;
  y: number;
}
export interface Box extends Point {
  width: number;
  height: number;
}
interface Size {
  width: number;
  height: number;
}
interface Spot {
  left: number;
  top: number;
  maxHeight: number;
}

/** Area of the cards (at screen scale) that a panel of `size` at `at` covers. */
function coveredBy(
  at: Spot,
  size: Size,
  view: Point & { zoom: number },
  cards: readonly Box[],
): number {
  const h = Math.min(size.height, at.maxHeight);
  let area = 0;
  for (const card of cards) {
    const x = view.x + card.x * view.zoom;
    const y = view.y + card.y * view.zoom;
    const dx =
      Math.min(at.left + size.width, x + card.width * view.zoom) -
      Math.max(at.left, x);
    const dy =
      Math.min(at.top + h, y + card.height * view.zoom) - Math.max(at.top, y);
    if (dx > 0 && dy > 0) area += dx * dy;
  }
  return area;
}

/** The places the panel may take around its anchor at (`sx`, `sy`): below, above, right and left of it, inside a canvas of `room` x `height`. */
function overlaySpots(
  { x: sx, y: sy }: Point,
  { width: w, height: h }: Size,
  room: number,
  height: number,
): Spot[] {
  const bottom = height - CANVAS_INSETS.bottom;
  const across = (x: number): number =>
    Math.min(Math.max(x, MARGIN), Math.max(room - w - MARGIN, MARGIN));
  const tall = bottom - MARGIN;
  const middle = Math.min(
    Math.max(sy - h / 2, MARGIN),
    Math.max(bottom - Math.min(h, tall), MARGIN),
  );
  const roomAbove = sy - GAP - MARGIN;
  const spots: Spot[] = [
    { left: across(sx - w / 2), top: sy + GAP, maxHeight: bottom - sy - GAP },
    {
      left: across(sx - w / 2),
      top: Math.max(sy - GAP - Math.min(h, roomAbove), MARGIN),
      maxHeight: roomAbove,
    },
    { left: across(sx + SIDE), top: middle, maxHeight: tall },
    { left: across(sx - SIDE - w), top: middle, maxHeight: tall },
  ];
  // A spot the canvas pushed back over the anchor, or with no room to read, is no spot.
  const clear = (c: Spot): boolean =>
    c.maxHeight >= MIN_HEIGHT &&
    (c.top >= sy + GAP / 2 ||
      c.top + Math.min(h, c.maxHeight) <= sy - GAP / 2 ||
      c.left >= sx + SIDE ||
      c.left + w <= sx - SIDE);
  return spots.filter(clear);
}

/**
 * The spot of the panel: the side of its anchor (in canvas pixels, seen through `view`) where it
 * covers the fewest cards. It never covers its anchor, and scrolls when the room is short.
 */
export function overlaySpot(input: {
  anchor: Point;
  view: Point & { zoom: number };
  cards: readonly Box[];
  room: number;
  height: number;
  size: Size;
}): Spot {
  const { anchor, view, cards, room, height, size } = input;
  const at = {
    x: view.x + anchor.x * view.zoom,
    y: view.y + anchor.y * view.zoom,
  };
  const cost = (c: Spot): number =>
    coveredBy(c, size, view, cards) +
    Math.max(0, size.height - c.maxHeight) * size.width;
  const best = overlaySpots(at, size, room, height).sort(
    (p, q) => cost(p) - cost(q),
  )[0] ?? {
    left: Math.max(at.x - size.width / 2, MARGIN),
    top: at.y + GAP,
    maxHeight: MIN_HEIGHT,
  };
  return { ...best, maxHeight: Math.max(best.maxHeight, MIN_HEIGHT) };
}
