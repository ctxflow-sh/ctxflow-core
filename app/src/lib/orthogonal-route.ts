/**
 * Orthogonal routes between nodes that keep clear of every other box. The route runs on a grid whose
 * lines are the sides of the boxes (kept off by a clearance) and the middle of every free channel
 * between them, so a line goes through the gaps and never over a card. It prefers few bends, the
 * middle of a channel and a lane no earlier route uses; a route that cannot be found is `null`.
 * Pure: the owner collects the boxes and draws the points.
 */

export interface Pt {
  x: number;
  y: number;
}

export interface Rect {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** Where a route leaves or enters a node: a point on its border and the direction that points away from the node. */
export interface Port extends Pt {
  dx: -1 | 0 | 1;
  dy: -1 | 0 | 1;
  /** What using this port instead of a better one costs, in pixels of route. */
  penalty: number;
}

/** A straight stretch of a route: on the line `at`, from `from` to `to`. */
interface Segment {
  at: number;
  from: number;
  to: number;
}

/** The segments of the routes made so far: a later route keeps off them. */
export interface UsedSegments {
  h: Segment[];
  v: Segment[];
}

/** An empty record of used segments. */
export function newUsed(): UsedSegments {
  return { h: [], v: [] };
}

/** Distance a route runs straight out of a port before it may turn. */
const STUB = 14;
/** Space kept between a route and a box. */
const CLEARANCE = 7;
const BEND = 22;
/** Extra cost, per pixel, of running along the side of a box and of sharing a lane with an earlier route; and of crossing one. */
const HUG = 0.5;
const SHARE = 1.6;
const CROSS = 14;
/** Lines closer than this count as the same lane. */
const LANE = 6;
/** Most grid points one route searches. */
const MAX_POINTS = 40_000;
const EPS = 0.01;

/** The four directions of a move; the opposite of `i` is `i ^ 1`. */
const DIRS: readonly (readonly [number, number])[] = [
  [1, 0],
  [-1, 0],
  [0, 1],
  [0, -1],
];

const round = (v: number): number => Math.round(v * 100) / 100;
const dirIndex = (dx: number, dy: number): number =>
  DIRS.findIndex(([x, y]) => x === dx && y === dy);

interface Box {
  x0: number;
  y0: number;
  x1: number;
  y1: number;
}

/** Sorted grid lines: the given borders inside `[lo, hi]`, the middle of each gap wide enough for a line, and two more lines either side of the middle of a wide one (lanes). */
function gridLines(
  borders: readonly number[],
  must: readonly number[],
  lo: number,
  hi: number,
): number[] {
  const base = [...new Set([...borders, ...must].map(round))]
    .filter((v) => v >= lo - EPS && v <= hi + EPS)
    .sort((a, b) => a - b);
  const all = new Set(base);
  base.slice(1).forEach((b, i) => {
    const a = base[i] ?? 0;
    const mid = (a + b) / 2;
    if (b - a >= 10) all.add(round(mid));
    if (b - a >= 30) {
      all.add(round(mid - 8));
      all.add(round(mid + 8));
    }
  });
  return [...all].sort((a, b) => a - b);
}

/** The grid of a route: its lines, and what a point or a move between two neighbours cannot cross. */
interface Grid {
  xs: number[];
  ys: number[];
  W: number;
  H: number;
  point: Uint8Array;
  /** The move from (ix, iy) to (ix + 1, iy), and to (ix, iy + 1). */
  moveH: Uint8Array;
  moveV: Uint8Array;
  hugX: Set<number>;
  hugY: Set<number>;
}

const strictlyIn = (v: number, lo: number, hi: number): boolean =>
  v > lo + EPS && v < hi - EPS;
/** The move from `a` to `b` lies inside `[lo, hi]`. */
const spans = (
  a: number,
  b: number | undefined,
  lo: number,
  hi: number,
): boolean => b !== undefined && a >= lo - EPS && b <= hi + EPS;

/** Index of the first line of `lines` that is at least `v`. */
function lowerBound(lines: readonly number[], v: number): number {
  let lo = 0;
  let hi = lines.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if ((lines[mid] ?? Infinity) < v) lo = mid + 1;
    else hi = mid;
  }
  return lo;
}

/** Marks what the box `r` blocks in the column `ix` of the grid, over the rows it reaches. */
function blockColumn(g: Grid, r: Box, ix: number, firstRow: number): void {
  const x = g.xs[ix] ?? 0;
  const insideX = strictlyIn(x, r.x0, r.x1);
  const spansX = spans(x, g.xs[ix + 1], r.x0, r.x1);
  if (!insideX && !spansX) return;
  for (let iy = firstRow; iy < g.H && (g.ys[iy] ?? 0) <= r.y1 + EPS; iy++) {
    const y = g.ys[iy] ?? 0;
    const insideY = strictlyIn(y, r.y0, r.y1);
    const i = ix * g.H + iy;
    if (insideX && insideY) g.point[i] = 1;
    if (spansX && insideY) g.moveH[i] = 1;
    if (insideX && spans(y, g.ys[iy + 1], r.y0, r.y1)) g.moveV[i] = 1;
  }
}

/** Marks what the box `r` blocks on the grid: only the lines it reaches are looked at. */
function block(g: Grid, r: Box): void {
  const firstRow = lowerBound(g.ys, r.y0 - EPS);
  for (
    let ix = lowerBound(g.xs, r.x0 - EPS);
    ix < g.W && (g.xs[ix] ?? 0) <= r.x1 + EPS;
    ix++
  ) {
    blockColumn(g, r, ix, firstRow);
  }
}

/** The grid for routes inside `region` around `obstacles`, with a line through each of the `stubs`; null when it is too big. */
function buildGrid(
  obstacles: readonly Rect[],
  region: Rect,
  stubs: readonly Pt[],
): Grid | null {
  const grown: Box[] = obstacles.map((r) => ({
    x0: round(r.x - CLEARANCE),
    y0: round(r.y - CLEARANCE),
    x1: round(r.x + r.width + CLEARANCE),
    y1: round(r.y + r.height + CLEARANCE),
  }));
  const xs = gridLines(
    [...grown.flatMap((r) => [r.x0, r.x1]), region.x, region.x + region.width],
    stubs.map((s) => s.x),
    region.x,
    region.x + region.width,
  );
  const ys = gridLines(
    [...grown.flatMap((r) => [r.y0, r.y1]), region.y, region.y + region.height],
    stubs.map((s) => s.y),
    region.y,
    region.y + region.height,
  );
  const W = xs.length;
  const H = ys.length;
  if (W === 0 || H === 0 || W * H > MAX_POINTS) return null;
  const grid: Grid = {
    xs,
    ys,
    W,
    H,
    point: new Uint8Array(W * H),
    moveH: new Uint8Array(W * H),
    moveV: new Uint8Array(W * H),
    hugX: new Set(grown.flatMap((r) => [r.x0, r.x1])),
    hugY: new Set(grown.flatMap((r) => [r.y0, r.y1])),
  };
  for (const r of grown) block(grid, r);
  return grid;
}

/** Cost of sharing a lane with the earlier routes of `lanes.parallel` and of crossing the ones of `lanes.across`, for a move on their line from `lo` to `hi`. */
function usedCost(lanes: Lanes, lo: number, hi: number): number {
  let cost = 0;
  for (const s of lanes.parallel) {
    cost += SHARE * Math.max(0, Math.min(hi, s.to) - Math.max(lo, s.from));
  }
  for (const s of lanes.across) {
    if (strictlyIn(s.at, lo, hi)) cost += CROSS;
  }
  return cost;
}

/** Cost of a straight move along a line with the `lines` used on it: its length, the side of a box it runs along, a lane that is taken, a line it crosses. */
function moveCost(g: Grid, lines: Lanes, a: Pt, b: Pt): number {
  const horizontal = Math.abs(a.y - b.y) < EPS;
  const len = Math.abs(a.x - b.x) + Math.abs(a.y - b.y);
  const along = horizontal ? g.hugY.has(a.y) : g.hugX.has(a.x);
  const hug = along ? HUG * len : 0;
  const lo = horizontal ? Math.min(a.x, b.x) : Math.min(a.y, b.y);
  const hi = horizontal ? Math.max(a.x, b.x) : Math.max(a.y, b.y);
  return len + hug + usedCost(lines, lo, hi);
}

/** The used segments that matter on one grid line: those in the same lane and those that cross it. */
interface Lanes {
  parallel: Segment[];
  across: Segment[];
}

/** The lanes of the line `at` (a row when `horizontal`) out of the used segments. */
function lanesOf(used: UsedSegments, at: number, horizontal: boolean): Lanes {
  const [same, other] = horizontal ? [used.h, used.v] : [used.v, used.h];
  return {
    parallel: same.filter((s) => Math.abs(s.at - at) < LANE),
    across: other.filter((s) => s.from < at && s.to > at),
  };
}

/** A binary min-heap of `[cost, value]`. */
class Heap {
  private readonly items: [number, number][] = [];
  get size(): number {
    return this.items.length;
  }
  private less(i: number, j: number): boolean {
    return (this.items[i]?.[0] ?? Infinity) < (this.items[j]?.[0] ?? Infinity);
  }
  private swap(i: number, j: number): void {
    const a = this.items[i];
    const b = this.items[j];
    if (a === undefined || b === undefined) return;
    this.items[i] = b;
    this.items[j] = a;
  }
  push(cost: number, value: number): void {
    this.items.push([cost, value]);
    let i = this.items.length - 1;
    while (i > 0 && this.less(i, (i - 1) >> 1)) {
      this.swap(i, (i - 1) >> 1);
      i = (i - 1) >> 1;
    }
  }
  pop(): [number, number] | undefined {
    const top = this.items[0];
    const last = this.items.pop();
    if (top !== undefined && last !== undefined && this.items.length > 0) {
      this.items[0] = last;
      this.siftDown();
    }
    return top;
  }
  private siftDown(): void {
    let i = 0;
    for (;;) {
      const l = 2 * i + 1;
      let m = i;
      if (l < this.items.length && this.less(l, m)) m = l;
      if (l + 1 < this.items.length && this.less(l + 1, m)) m = l + 1;
      if (m === i) return;
      this.swap(i, m);
      i = m;
    }
  }
}

/** Removes the middle point of every straight run and every repeated point. */
function simplify(points: readonly Pt[]): Pt[] {
  const same = (a: Pt, b: Pt): boolean =>
    Math.abs(a.x - b.x) < EPS && Math.abs(a.y - b.y) < EPS;
  const straight = (a: Pt, b: Pt, c: Pt): boolean =>
    (Math.abs(a.x - b.x) < EPS && Math.abs(b.x - c.x) < EPS) ||
    (Math.abs(a.y - b.y) < EPS && Math.abs(b.y - c.y) < EPS);
  const out: Pt[] = [];
  for (const p of points) {
    const a = out.at(-2);
    const b = out.at(-1);
    if (b !== undefined && same(b, p)) continue;
    if (a !== undefined && b !== undefined && straight(a, b, p)) {
      out[out.length - 1] = p;
    } else {
      out.push(p);
    }
  }
  return out;
}

/** The point a route runs to before it turns into a port (`STUB` pixels straight out of it). */
const stubOf = (p: Port): Pt => ({
  x: round(p.x + p.dx * STUB),
  y: round(p.y + p.dy * STUB),
});

/** The search over a grid: states are a grid point and the direction it was reached in. */
class Search {
  readonly cost: Float64Array;
  readonly parent: Int32Array;
  /** Cost of the move out of a grid point in a direction, once worked out (NaN: not yet). */
  private readonly moves: Float64Array;
  /** Distance to the nearest target stub of each grid point, once worked out (NaN: not yet). */
  private readonly guide: Float64Array;
  /** The used segments that matter on each row and column, worked out when a move first needs them. */
  private readonly rows: (Lanes | undefined)[] = [];
  private readonly cols: (Lanes | undefined)[] = [];
  readonly heap = new Heap();
  readonly start = new Map<number, Port>();
  /** Target ports by the grid point of their stub. */
  readonly goals = new Map<number, Port[]>();
  /** The stubs of the target ports: the search is guided to the nearest (A*; the cost of a move is never less than its length). */
  private readonly targets: Pt[] = [];
  constructor(
    private readonly g: Grid,
    private readonly used: UsedSegments,
  ) {
    this.cost = new Float64Array(g.W * g.H * 4).fill(Infinity);
    this.parent = new Int32Array(g.W * g.H * 4).fill(-1);
    this.moves = new Float64Array(g.W * g.H * 4).fill(NaN);
    this.guide = new Float64Array(g.W * g.H).fill(NaN);
  }
  /** Grid point of `p`, when it is on the grid and free. */
  nodeAt(p: Pt): number | undefined {
    const ix = this.g.xs.indexOf(p.x);
    const iy = this.g.ys.indexOf(p.y);
    const node = ix < 0 || iy < 0 ? undefined : ix * this.g.H + iy;
    return node === undefined || this.g.point[node] ? undefined : node;
  }
  /** Least distance, along the axes, from a grid point to a target stub. */
  private toGoal(node: number): number {
    const known = this.guide[node] ?? NaN;
    if (!Number.isNaN(known)) return known;
    const x = this.g.xs[Math.floor(node / this.g.H)] ?? 0;
    const y = this.g.ys[node % this.g.H] ?? 0;
    let least = Infinity;
    for (const t of this.targets) {
      least = Math.min(least, Math.abs(t.x - x) + Math.abs(t.y - y));
    }
    this.guide[node] = least;
    return least;
  }
  pointOf(node: number): Pt {
    return {
      x: this.g.xs[Math.floor(node / this.g.H)] ?? 0,
      y: this.g.ys[node % this.g.H] ?? 0,
    };
  }
  /** Starts a route at each source port whose stub is on the grid. */
  seed(from: readonly Port[]): void {
    for (const p of from) {
      const node = this.nodeAt(stubOf(p));
      const dir = dirIndex(p.dx, p.dy);
      if (node === undefined || dir < 0) continue;
      const state = node * 4 + dir;
      const c = p.penalty + STUB;
      if (c >= (this.cost[state] ?? Infinity)) continue;
      this.cost[state] = c;
      this.start.set(state, p);
      this.heap.push(c + this.toGoal(node), state);
    }
  }
  addGoals(to: readonly Port[]): void {
    for (const q of to) {
      const node = this.nodeAt(stubOf(q));
      if (node !== undefined) {
        this.goals.set(node, [...(this.goals.get(node) ?? []), q]);
        this.targets.push(stubOf(q));
      }
    }
  }
  /** The grid point next to `node` in direction `nd` and the cost of the move, or undefined when it is blocked. */
  step(node: number, nd: number): { next: number; move: number } | undefined {
    const g = this.g;
    const [mx, my] = DIRS[nd] ?? [0, 0];
    const ix = Math.floor(node / g.H) + mx;
    const iy = (node % g.H) + my;
    if (ix < 0 || ix >= g.W || iy < 0 || iy >= g.H) return undefined;
    const next = ix * g.H + iy;
    const low = mx < 0 || my < 0 ? next : node;
    const blocked = (mx === 0 ? g.moveV : g.moveH)[low];
    if (blocked || g.point[next]) return undefined;
    const slot = node * 4 + nd;
    let move = this.moves[slot] ?? NaN;
    if (Number.isNaN(move)) {
      const horizontal = my === 0;
      const line = horizontal ? node % g.H : Math.floor(node / g.H);
      const lanes = horizontal ? this.rows : this.cols;
      const known = lanes[line];
      const here =
        known ??
        lanesOf(
          this.used,
          horizontal ? (g.ys[line] ?? 0) : (g.xs[line] ?? 0),
          horizontal,
        );
      lanes[line] = here;
      move = moveCost(g, here, this.pointOf(node), this.pointOf(next));
      this.moves[slot] = move;
    }
    return { next, move };
  }
  /** States taken off the heap so far. */
  pops = 0;
  /** Runs to the cheapest goal, or until `limit` states were taken off the heap (then the best goal so far, if any). */
  run(limit: number): { port: Port; from: number } | null {
    let best = Infinity;
    let found: { port: Port; from: number } | null = null;
    for (;;) {
      const top = this.heap.pop();
      if (top === undefined || top[0] > best || this.pops >= limit) {
        return found;
      }
      this.pops++;
      const [f, state] = top;
      const c = this.cost[state] ?? Infinity;
      const node = Math.floor(state / 4);
      if (f > c + this.toGoal(node) + EPS) continue;
      const dir = state % 4;
      for (const q of this.goals.get(node) ?? []) {
        const turn = dirIndex(-q.dx, -q.dy) === dir ? 0 : BEND;
        const total = c + turn + STUB + q.penalty;
        if (total < best) {
          best = total;
          found = { port: q, from: state };
        }
      }
      this.expand(node, dir, c, state);
    }
  }
  private expand(node: number, dir: number, c: number, state: number): void {
    for (let nd = 0; nd < 4; nd++) {
      // No U-turn.
      if (nd === (dir ^ 1)) continue;
      const to = this.step(node, nd);
      if (to === undefined) continue;
      const cost = c + to.move + (nd === dir ? 0 : BEND);
      const ns = to.next * 4 + nd;
      if (cost < (this.cost[ns] ?? Infinity)) {
        this.cost[ns] = cost;
        this.parent[ns] = state;
        this.heap.push(cost + this.toGoal(to.next), ns);
      }
    }
  }
  /** The points of the route that ends in `last` and enters `end`. */
  trace(last: number, end: Port): Pt[] | null {
    const chain: number[] = [];
    for (let s = last; s >= 0; s = this.parent[s] ?? -1) chain.push(s);
    chain.reverse();
    const first = chain[0];
    const begin = first === undefined ? undefined : this.start.get(first);
    if (begin === undefined) return null;
    return simplify([
      { x: begin.x, y: begin.y },
      ...chain.map((s) => this.pointOf(Math.floor(s / 4))),
      { x: end.x, y: end.y },
    ]);
  }
}

/**
 * Routes from one of the `from` ports to one of the `to` ports, inside `region`, around `obstacles`.
 * The route leaves a port straight out for `STUB` pixels and arrives the same way. Null when no
 * route exists, or the grid is too big for what is left of `budget` (grid points all the routes of
 * one layout may search: the search is then skipped, so a big graph costs a bounded time). When
 * `budget.work` is set it also caps the states that all the searches may take off the heap: a
 * search that cannot reach its goal (a port boxed in by cards that overlap) then stops at once.
 */
export function routeOrthogonal(
  from: readonly Port[],
  to: readonly Port[],
  obstacles: readonly Rect[],
  region: Rect,
  used: UsedSegments,
  budget: { left: number; work?: number },
): Pt[] | null {
  if (budget.work !== undefined && budget.work <= 0) return null;
  const near = obstacles.filter((r) => reaches(r, region));
  const grid = buildGrid(near, region, [...from, ...to].map(stubOf));
  const size = grid === null ? Infinity : grid.W * grid.H;
  if (grid === null || size > budget.left) return null;
  budget.left -= size;
  const search = new Search(grid, localUsed(used, region));
  search.addGoals(to);
  search.seed(from);
  const goal = search.run(budget.work ?? Infinity);
  if (budget.work !== undefined) budget.work -= search.pops;
  return goal === null ? null : search.trace(goal.from, goal.port);
}

/** The box `r`, with its clearance, reaches into `region`. */
function reaches(r: Rect, region: Rect): boolean {
  return (
    r.x - CLEARANCE < region.x + region.width &&
    r.x + r.width + CLEARANCE > region.x &&
    r.y - CLEARANCE < region.y + region.height &&
    r.y + r.height + CLEARANCE > region.y
  );
}

/** The used segments that run through `region` (the others cannot matter to a route inside it). */
function localUsed(used: UsedSegments, region: Rect): UsedSegments {
  const x1 = region.x + region.width;
  const y1 = region.y + region.height;
  return {
    h: used.h.filter(
      (s) =>
        s.at > region.y - LANE &&
        s.at < y1 + LANE &&
        s.to > region.x &&
        s.from < x1,
    ),
    v: used.v.filter(
      (s) =>
        s.at > region.x - LANE &&
        s.at < x1 + LANE &&
        s.to > region.y &&
        s.from < y1,
    ),
  };
}

/** Records the segments of a route, so the next ones keep off them. */
export function markUsed(used: UsedSegments, points: readonly Pt[]): void {
  points.slice(1).forEach((b, i) => {
    const a = points[i];
    if (a === undefined) return;
    if (Math.abs(a.y - b.y) < EPS) {
      used.h.push({
        at: a.y,
        from: Math.min(a.x, b.x),
        to: Math.max(a.x, b.x),
      });
    } else {
      used.v.push({
        at: a.x,
        from: Math.min(a.y, b.y),
        to: Math.max(a.y, b.y),
      });
    }
  });
}
