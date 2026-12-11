/**
 * Clusters of drafts that describe one operation, for the `dedup` stage. A cluster starts as the
 * drafts of one span (span identity: two adapters read the same span) and grows by two rules,
 * both pure functions of the drafts and the span tree of the trace, and independent of the order
 * in which spans or drafts arrive:
 *
 * - nested: a child cluster joins the first ancestor described by any draft, when that ancestor
 *   is a fitting parent and the child is its only child (a retriever inside a retriever);
 * - siblings: clusters under the same parent that the caller gives one key (same content) and
 *   whose spans overlap in time are one operation seen twice (two instrumentations of one call
 *   that the span tree does not nest);
 * - cross dialect: two clusters that no common adapter wrote, whose content agrees, that are
 *   related (one span encloses the other) or overlap a lot in time, join: two instrumentations
 *   on one call. Best matches first, ties by content, so parallel calls pair up one to one.
 *
 * Candidates are found without comparing every pair: a sweep over the start times gives the
 * overlapping intervals and a walk up the parent links gives the enclosing spans.
 */
import type { Provenance } from "../trace/types";
import { hull, overlap, type Interval, type SpanIndex } from "./trace-index";

/** Drafts that are one operation, and the spans they come from. */
export interface Cluster<T> {
  spans: string[];
  drafts: T[];
}

/** One cluster per span, in the order spans first appear. */
export function clusterBySpan<T>(
  drafts: readonly T[],
  spanOf: (draft: T) => string,
): Cluster<T>[] {
  const bySpan = new Map<string, Cluster<T>>();
  for (const d of drafts) {
    const span = spanOf(d);
    const found = bySpan.get(span);
    if (found === undefined) bySpan.set(span, { spans: [span], drafts: [d] });
    else found.drafts.push(d);
  }
  return [...bySpan.values()];
}

/** Disjoint-set over cluster positions. */
class Groups {
  private readonly parent: number[];

  constructor(size: number) {
    this.parent = Array.from({ length: size }, (_, i) => i);
  }

  find(i: number): number {
    let root = i;
    while (this.parent[root] !== root) root = this.parent[root] ?? root;
    this.parent[i] = root;
    return root;
  }

  /** Joins the groups of `a` and `b`; the smaller position stays the root. */
  union(a: number, b: number): void {
    const [ra, rb] = [this.find(a), this.find(b)];
    if (ra === rb) return;
    this.parent[Math.max(ra, rb)] = Math.min(ra, rb);
  }
}

/** Smallest span id of a cluster: its identity, whatever the arrival order. */
const keyOf = <T>(c: Cluster<T>): string =>
  c.spans.reduce((a, b) => (b < a ? b : a));

/** The merged clusters, with spans and order that depend on content only. */
function collapse<T>(
  clusters: readonly Cluster<T>[],
  groups: Groups,
): Cluster<T>[] {
  const out = new Map<number, Cluster<T>>();
  clusters.forEach((c, i) => {
    const root = groups.find(i);
    const into = out.get(root);
    if (into === undefined)
      out.set(root, { spans: [...c.spans], drafts: [...c.drafts] });
    else {
      into.spans.push(...c.spans);
      into.drafts.push(...c.drafts);
    }
  });
  const merged = [...out.values()];
  for (const c of merged) c.spans.sort();
  return merged.sort((a, b) => (keyOf(a) < keyOf(b) ? -1 : 1));
}

/** The cluster that owns each span, and the spans a walk up the tree stops at (owned or described). */
function spanOwners<T>(
  clusters: readonly Cluster<T>[],
  described: ReadonlySet<string>,
): { ofSpan: Map<string, number>; stops: (span: string) => boolean } {
  const ofSpan = new Map<string, number>();
  clusters.forEach((c, i) => c.spans.forEach((s) => ofSpan.set(s, i)));
  return {
    ofSpan,
    stops: (span) => ofSpan.has(span) || described.has(span),
  };
}

/** Which clusters may nest: a `child` joins its parent when it is the only child. */
export interface NestedRule<T> {
  isChild: (cluster: Cluster<T>) => boolean;
  isParent: (cluster: Cluster<T>) => boolean;
  /** Extra condition on a parent that `isParent` accepted (e.g. the same side). */
  fits: (child: Cluster<T>, parent: Cluster<T>) => boolean;
}

/**
 * A child cluster joins the first ancestor that any draft describes (`described`: turn, LLM and
 * tool spans), when that ancestor is a fitting parent. A described ancestor that is not a fitting
 * parent ends the search: intermediates are never skipped. The child joins only when it is the
 * only child of that parent: a tool that ran two searches keeps both (merging them would drop
 * documents).
 */
export function mergeNested<T>(
  clusters: readonly Cluster<T>[],
  index: SpanIndex,
  rule: NestedRule<T>,
  described: ReadonlySet<string>,
): Cluster<T>[] {
  const { ofSpan, stops } = spanOwners(clusters, described);
  const parentOf = new Map<number, number>();
  const children = new Map<number, number>();
  clusters.forEach((c, i) => {
    if (!rule.isChild(c)) return;
    for (const span of c.spans) {
      const anc = index.findAncestor(span, stops);
      const p = anc === undefined ? undefined : ofSpan.get(anc);
      const parent = p === undefined ? undefined : clusters[p];
      if (
        p === undefined ||
        p === i ||
        parent === undefined ||
        !rule.isParent(parent) ||
        !rule.fits(c, parent)
      )
        continue;
      parentOf.set(i, p);
      children.set(p, (children.get(p) ?? 0) + 1);
      return;
    }
  });
  const groups = new Groups(clusters.length);
  for (const [child, parent] of parentOf) {
    if (children.get(parent) === 1) groups.union(child, parent);
  }
  return collapse(clusters, groups);
}

/** Which sibling clusters are one operation: same `key`, same parent, overlapping in time. */
export interface SiblingRule<T> {
  /** Content that must be equal; undefined when the cluster cannot be compared. */
  key: (cluster: Cluster<T>) => string | undefined;
  /** Time range of a cluster. */
  interval: (cluster: Cluster<T>) => Interval | undefined;
}

/** Share of the union that two sibling clusters must overlap to be one operation. */
const SIBLING_OVERLAP = 0.8;

/**
 * Clusters with the same key whose nearest ancestor that any draft describes (`described`) or
 * another cluster owns is the same span, and whose intervals overlap by at least 0.8 of their
 * union of the earliest member of the group (its anchor), join. This is for twin spans that are siblings: a manual span next to the span a
 * framework instrumentation parents to its own dispatcher. Clusters without a parent never join.
 */
export function mergeSiblings<T>(
  clusters: readonly Cluster<T>[],
  index: SpanIndex,
  rule: SiblingRule<T>,
  described: ReadonlySet<string>,
): Cluster<T>[] {
  const { stops } = spanOwners(clusters, described);
  interface Member {
    at: number;
    key: string;
    interval: Interval | undefined;
  }
  const byGroup = new Map<string, Member[]>();
  clusters.forEach((c, at) => {
    const key = rule.key(c);
    const parent = c.spans
      .map((s) => index.findAncestor(s, stops))
      .reduce<string | undefined>(
        (a, b) => (a === undefined || (b !== undefined && b < a) ? b : a),
        undefined,
      );
    if (key === undefined || parent === undefined) return;
    const group = `${parent}\u0000${key}`;
    const member = { at, key: keyOf(c), interval: rule.interval(c) };
    const list = byGroup.get(group);
    if (list === undefined) byGroup.set(group, [member]);
    else list.push(member);
  });
  const groups = new Groups(clusters.length);
  for (const list of byGroup.values()) {
    // Earliest start first (ties by span id), so the result does not depend on arrival order: a
    // member joins the first anchor it overlaps with, else it becomes an anchor itself.
    list.sort(
      (a, b) =>
        (a.interval?.start ?? Infinity) - (b.interval?.start ?? Infinity) ||
        (a.key < b.key ? -1 : 1),
    );
    const heads: Member[] = [];
    for (const m of list) {
      const head = heads.find(
        (h) => overlap(h.interval, m.interval) >= SIBLING_OVERLAP,
      );
      if (head === undefined) heads.push(m);
      else groups.union(head.at, m.at);
    }
  }
  return collapse(clusters, groups);
}

/** A node for candidate search: the spans it is made of and its time range. */
export interface RelatedNode {
  spans: readonly string[];
  interval: Interval | undefined;
}

const pairKey = (a: number, b: number, n: number): number =>
  a < b ? a * n + b : b * n + a;

/** Candidates kept per node and per other group by the sweep: the ones that started nearest. */
const MAX_PER_NODE = 64;
/** Entries of an active list the sweep looks at, newest first. */
const SCAN_WINDOW = 256;
/** Enclosing spans of one span that take part as candidates (the nearest ones). */
const MAX_ENCLOSING = 16;
/** A call with more enclosed candidates than this is a wrapper, without counting them. */
const MAX_ENCLOSED = 64;

/** The newest entries of an active list that an interval starting at `iv.start` can still reach. */
function nearestReachable(
  list: readonly number[],
  nodes: readonly RelatedNode[],
  iv: Interval,
  reach?: (node: number) => number,
): number[] {
  const out: number[] = [];
  const floor = Math.max(0, list.length - SCAN_WINDOW);
  for (let k = list.length - 1; k >= floor && out.length < MAX_PER_NODE; k--) {
    const m = list[k] ?? 0;
    const mi = nodes[m]?.interval;
    if (mi === undefined) continue;
    if (iv.start - mi.start <= (reach?.(m) ?? mi.end - mi.start)) out.push(m);
  }
  return out;
}

/**
 * Pairs of nodes of different groups whose intervals overlap, by a sweep over the start times.
 * `reach` is the largest start lag an earlier node can have to pair with a later one (default:
 * its length, that is, the intervals touch). Per node only the nearest starts of each other group
 * are paired, so a fan-out of overlapping spans stays near linear.
 */
export function overlappingPairs(
  nodes: readonly RelatedNode[],
  groupOf: (node: number) => number,
  reach?: (node: number) => number,
): [number, number][] {
  const order = nodes
    .flatMap((n, i) => (n.interval === undefined ? [] : [i]))
    .sort((a, b) => {
      const [x, y] = [nodes[a]?.interval, nodes[b]?.interval];
      return (
        (x?.start ?? 0) - (y?.start ?? 0) ||
        (x?.end ?? 0) - (y?.end ?? 0) ||
        a - b
      );
    });
  const active = new Map<number, number[]>();
  const out: [number, number][] = [];
  for (const n of order) {
    const iv = nodes[n]?.interval;
    if (iv === undefined) continue;
    const group = groupOf(n);
    for (const [other, list] of active) {
      if (other === group) continue;
      for (const m of nearestReachable(list, nodes, iv, reach))
        out.push([m, n]);
    }
    const own = active.get(group);
    if (own === undefined) active.set(group, [n]);
    else own.push(n);
  }
  return out;
}

/** Pairs `[outer, inner]` of nodes where a span of the first is an ancestor of a span of the second. */
export function enclosingPairs(
  nodes: readonly RelatedNode[],
  index: SpanIndex,
): [number, number][] {
  const owner = new Map<string, number>();
  nodes.forEach((n, i) => n.spans.forEach((s) => owner.set(s, i)));
  const seen = new Set<number>();
  const out: [number, number][] = [];
  nodes.forEach((n, i) => {
    for (const span of n.spans) {
      let found = 0;
      index.findAncestor(span, (anc) => {
        const o = owner.get(anc);
        if (o === undefined || o === i) return false;
        const key = pairKey(i, o, nodes.length);
        if (!seen.has(key)) {
          seen.add(key);
          out.push([o, i]);
        }
        return ++found >= MAX_ENCLOSING;
      });
    }
  });
  return out;
}

/** True when a span of `a` encloses a span of `b` (or the other way round unless `oneWay`). */
function isEnclosing(
  a: readonly string[],
  b: readonly string[],
  index: SpanIndex,
  oneWay = false,
): boolean {
  return a.some((s) =>
    b.some(
      (t) => index.isAncestor(s, t) || (!oneWay && index.isAncestor(t, s)),
    ),
  );
}

/** Bounds this close (microseconds) count as the same bound: clocks and instrumentation jitter. */
const BOUND_TOLERANCE_US = 500;

/** Intersection over union of two intervals, in [0, 1]; two equal points count as 1. */
export function iou(a: Interval, b: Interval): number {
  const inter = Math.min(a.end, b.end) - Math.max(a.start, b.start);
  if (inter < 0) return 0;
  const union = Math.max(a.end, b.end) - Math.min(a.start, b.start);
  return union === 0 ? 1 : inter / union;
}

/** `iou`, but two intervals whose bounds are both within the tolerance are identical. */
function closeIou(a: Interval, b: Interval): number {
  const same =
    Math.abs(a.start - b.start) <= BOUND_TOLERANCE_US &&
    Math.abs(a.end - b.end) <= BOUND_TOLERANCE_US;
  return same ? 1 : iou(a, b);
}

/** Overlap needed when the content of two clusters shows they are one call (same usage, same documents). */
const MIN_IOU_EVIDENCE = 0.8;
/** Overlap needed when nothing else tells two calls of the same name apart (parallel calls overlap a lot). */
const MIN_IOU_BARE = 0.95;
/** Overlap needed when the content differs in a way that may be a format (document refs): the same interval. */
const MIN_IOU_WEAK = 1;

/**
 * How well the content of two clusters agrees: `evidence` (same usage or documents), `neutral`
 * (nothing to compare, or close), `weak` (differs, but may be a format difference); `undefined`
 * means they cannot be one call.
 */
export type Agreement = "evidence" | "neutral" | "weak" | undefined;

const STRENGTH = { evidence: 2, neutral: 1, weak: 0 } as const;
const NEEDED_IOU = {
  evidence: MIN_IOU_EVIDENCE,
  neutral: MIN_IOU_BARE,
  weak: MIN_IOU_WEAK,
} as const;

/** What makes two clusters candidates for the cross-dialect merge; `F` are facts per cluster. */
export interface CrossRule<T extends { prov: Provenance }, F> {
  /** Facts of a cluster, computed once. */
  facts: (cluster: Cluster<T>) => F;
  /** Clusters that are not enclosed one in the other merge only inside one such key. */
  overlapKey: (facts: F) => string;
  /** Enclosed clusters merge only inside one such key (coarser than `overlapKey`). */
  relatedKey: (facts: F) => string;
  /** Content agreement; `related` is true when one span encloses the other. */
  agree: (a: F, b: F, related: boolean) => Agreement;
  /** Span a draft was read from. */
  spanOf: (draft: T) => string;
  /** Time range of one draft, used when its spans are not in the span tree. */
  draftInterval: (draft: T) => Interval | undefined;
}

interface Info {
  /** Adapters of the outermost span of the cluster: the dialect that wrote the operation. */
  adapters: ReadonlySet<string>;
  adapterKey: string;
  interval: Interval | undefined;
  parents: ReadonlySet<string>;
}

interface Item<T, F> {
  cluster: Cluster<T>;
  info: Info;
  facts: F;
}

interface Candidate {
  a: number;
  b: number;
  related: boolean;
  /** Position of the cluster that encloses the other, when related. */
  outer: number;
  inner: number;
  strength: number;
  iou: number;
  distance: number;
  sameParent: boolean;
}

const disjoint = (a: ReadonlySet<string>, b: ReadonlySet<string>): boolean =>
  [...a].every((x) => !b.has(x));

function describe<T extends { prov: Provenance }, F>(
  c: Cluster<T>,
  index: SpanIndex,
  rule: CrossRule<T, F>,
): Info {
  const outer = [...c.spans].sort(
    (a, b) => index.depth(a) - index.depth(b) || (a < b ? -1 : 1),
  )[0];
  const atOuter = c.drafts.filter((d) => rule.spanOf(d) === outer);
  const adapters = new Set(
    (atOuter.length > 0 ? atOuter : c.drafts).map((d) => d.prov.adapter),
  );
  const known = c.spans.map((s) => index.interval(s));
  const fromSpans = hull(known);
  const interval =
    known.some((i) => i === undefined) || fromSpans === undefined
      ? hull(c.drafts.map(rule.draftInterval))
      : fromSpans;
  return {
    adapters,
    adapterKey: [...adapters].sort().join("|"),
    interval,
    parents: new Set(c.spans.map((s) => index.parentOf(s) ?? "")),
  };
}

/** Buckets of cluster positions, skipping those where no two members could differ in dialect. */
function bucketsOf<T, F>(
  items: readonly Item<T, F>[],
  keyOfItem: (facts: F) => string,
): number[][] {
  const buckets = new Map<string, number[]>();
  items.forEach((item, i) => {
    const key = keyOfItem(item.facts);
    const list = buckets.get(key);
    if (list === undefined) buckets.set(key, [i]);
    else list.push(i);
  });
  return [...buckets.values()].filter(
    (m) =>
      m.length > 1 && new Set(m.map((i) => items[i]?.info.adapterKey)).size > 1,
  );
}

/** Best first: enclosed, then content, then overlap, then closest bounds, same parent, position. */
function compare(x: Candidate, y: Candidate): number {
  return (
    Number(y.related) - Number(x.related) ||
    y.strength - x.strength ||
    y.iou - x.iou ||
    x.distance - y.distance ||
    Number(y.sameParent) - Number(x.sameParent) ||
    x.a - y.a ||
    x.b - y.b
  );
}

/**
 * Related candidates of a wrapper are dropped: an enclosing call is the twin of the nearest
 * enclosed candidate only when that one is alone (the candidates that another candidate of the
 * same call encloses do not count). Two or more nearest ones mean the call wraps several calls.
 */
function withoutWrappers<T, F>(
  found: Iterable<Candidate>,
  items: readonly Item<T, F>[],
  index: SpanIndex,
): Candidate[] {
  const byOuter = new Map<number, Candidate[]>();
  const kept: Candidate[] = [];
  for (const c of found) {
    if (!c.related) {
      kept.push(c);
      continue;
    }
    const list = byOuter.get(c.outer);
    if (list === undefined) byOuter.set(c.outer, [c]);
    else list.push(c);
  }
  for (const list of byOuter.values()) {
    if (list.length > MAX_ENCLOSED) continue;
    const nearest = list.filter(
      (c) =>
        !list.some(
          (o) =>
            o !== c &&
            isEnclosing(
              items[o.inner]?.cluster.spans ?? [],
              items[c.inner]?.cluster.spans ?? [],
              index,
              true,
            ),
        ),
    );
    if (nearest.length === 1) kept.push(...nearest);
  }
  return kept;
}

/** Joins the clusters of different dialects that describe one operation (see the file header). */
export function mergeCrossDialect<T extends { prov: Provenance }, F>(
  input: readonly Cluster<T>[],
  index: SpanIndex,
  rule: CrossRule<T, F>,
): Cluster<T>[] {
  // Positions follow the content order, so ties never depend on arrival.
  const clusters = [...input].sort((a, b) => (keyOf(a) < keyOf(b) ? -1 : 1));
  const items: Item<T, F>[] = clusters.map((cluster) => ({
    cluster,
    info: describe(cluster, index, rule),
    facts: rule.facts(cluster),
  }));
  const n = items.length;
  const found = new Map<number, Candidate>();
  const consider = (a: number, b: number, related: boolean): void => {
    const [ia, ib] = [items[a], items[b]];
    const k = pairKey(a, b, n);
    if (ia === undefined || ib === undefined || found.has(k)) return;
    if (!disjoint(ia.info.adapters, ib.info.adapters)) return;
    const verdict = rule.agree(ia.facts, ib.facts, related);
    if (verdict === undefined) return;
    const [x, y] = [ia.info.interval, ib.info.interval];
    const overlap = x === undefined || y === undefined ? 0 : closeIou(x, y);
    if (!related && overlap < NEEDED_IOU[verdict]) return;
    const aOuter = isEnclosing(ia.cluster.spans, ib.cluster.spans, index, true);
    found.set(k, {
      a: Math.min(a, b),
      b: Math.max(a, b),
      related,
      outer: aOuter ? a : b,
      inner: aOuter ? b : a,
      strength: STRENGTH[verdict],
      iou: overlap,
      distance:
        x === undefined || y === undefined
          ? Infinity
          : Math.abs(x.start - y.start) + Math.abs(x.end - y.end),
      sameParent: [...ia.info.parents].some(
        (p) => p !== "" && ib.info.parents.has(p),
      ),
    });
  };
  const adapterGroups = new Map<string, number>();
  const groupOfItem = (i: number): number => {
    const key = items[i]?.info.adapterKey ?? "";
    const known = adapterGroups.get(key);
    if (known !== undefined) return known;
    adapterGroups.set(key, adapterGroups.size);
    return adapterGroups.size - 1;
  };
  const nodeOf = (i: number): RelatedNode => ({
    spans: items[i]?.cluster.spans ?? [],
    interval: items[i]?.info.interval,
  });
  for (const members of bucketsOf(items, (f) => rule.overlapKey(f))) {
    const nodes = members.map(nodeOf);
    const lag = (m: number): number => {
      const iv = nodes[m]?.interval;
      return iv === undefined
        ? 0
        : (iv.end - iv.start) * (1 - MIN_IOU_EVIDENCE) + BOUND_TOLERANCE_US;
    };
    for (const [p, q] of overlappingPairs(
      nodes,
      (m) => groupOfItem(members[m] ?? 0),
      lag,
    )) {
      const [a, b] = [members[p] ?? 0, members[q] ?? 0];
      consider(
        a,
        b,
        isEnclosing(
          items[a]?.cluster.spans ?? [],
          items[b]?.cluster.spans ?? [],
          index,
        ),
      );
    }
  }
  for (const members of bucketsOf(items, (f) => rule.relatedKey(f))) {
    for (const [p, q] of enclosingPairs(members.map(nodeOf), index)) {
      consider(members[p] ?? 0, members[q] ?? 0, true);
    }
  }
  const groups = new Groups(n);
  const joined = items.map((i) => i.info.adapters);
  const ranked = withoutWrappers(found.values(), items, index).sort(compare);
  for (const { a, b } of ranked) {
    const [ra, rb] = [groups.find(a), groups.find(b)];
    const [sa, sb] = [joined[ra], joined[rb]];
    if (ra === rb || sa === undefined || sb === undefined || !disjoint(sa, sb))
      continue;
    groups.union(ra, rb);
    joined[groups.find(ra)] = new Set([...sa, ...sb]);
  }
  return collapse(clusters, groups);
}
