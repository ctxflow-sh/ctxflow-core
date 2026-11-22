/**
 * Clusters of drafts that describe one operation, for the `dedup` stage. A cluster starts as the
 * drafts of one span (span identity: two adapters read the same span) and grows by two rules,
 * both pure functions of the drafts and the span tree of the trace, and independent of the order
 * in which spans or drafts arrive:
 *
 * - nested: a child cluster joins the first ancestor described by any draft, when that ancestor
 *   is a fitting parent and the child is its only child (a retriever inside a retriever);
 * - cross dialect: two clusters that no common adapter wrote, whose content agrees, that are
 *   related (one span encloses the other) or overlap a lot in time, join: two instrumentations
 *   on one call. Best matches first, ties by content, so parallel calls pair up one to one.
 *
 * Candidates are found without comparing every pair: a sweep over the start times gives the
 * overlapping intervals and a walk up the parent links gives the enclosing spans.
 */
import type { Provenance } from "./types";
import { hull, type Interval, type SpanIndex } from "./trace-index";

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
  const ofSpan = new Map<string, number>();
  clusters.forEach((c, i) => c.spans.forEach((s) => ofSpan.set(s, i)));
  const stops = (span: string) => ofSpan.has(span) || described.has(span);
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

/** A node for candidate search: the spans it is made of and its time range. */
export interface RelatedNode {
  spans: readonly string[];
  interval: Interval | undefined;
}

const pairKey = (a: number, b: number, n: number): number =>
  a < b ? a * n + b : b * n + a;

/** Pairs of nodes whose intervals touch or overlap, by a sweep over the start times. */
export function overlappingPairs(
  nodes: readonly RelatedNode[],
  sideOf?: (node: number) => 0 | 1,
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
  const active: number[][] = [[], []];
  const out: [number, number][] = [];
  for (const n of order) {
    const iv = nodes[n]?.interval;
    if (iv === undefined) continue;
    const side = sideOf?.(n) ?? 0;
    const list = active[sideOf === undefined ? 0 : 1 - side] ?? [];
    let kept = 0;
    for (const m of list) {
      if ((nodes[m]?.interval?.end ?? 0) < iv.start) continue;
      list[kept++] = m;
      out.push([m, n]);
    }
    list.length = kept;
    active[sideOf === undefined ? 0 : side]?.push(n);
  }
  return out;
}

/** Pairs of nodes where a span of one is an ancestor of a span of the other. */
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
      index.findAncestor(span, (anc) => {
        const o = owner.get(anc);
        if (
          o !== undefined &&
          o !== i &&
          !seen.has(pairKey(i, o, nodes.length))
        ) {
          seen.add(pairKey(i, o, nodes.length));
          out.push([o, i]);
        }
        return false;
      });
    }
  });
  return out;
}

/** True when a span of `a` encloses a span of `b` or the other way round. */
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

/** Intersection over union of two intervals, in [0, 1]; two equal points count as 1. */
export function iou(a: Interval, b: Interval): number {
  const inter = Math.min(a.end, b.end) - Math.max(a.start, b.start);
  if (inter < 0) return 0;
  const union = Math.max(a.end, b.end) - Math.min(a.start, b.start);
  return union === 0 ? 1 : inter / union;
}

/** Overlap needed when the content of two clusters shows they are one call (same usage, same documents). */
const MIN_IOU_EVIDENCE = 0.8;
/** Overlap needed when nothing else tells two calls of the same name apart (parallel calls overlap a lot). */
const MIN_IOU_BARE = 0.95;

/** How well the content of two clusters agrees: `undefined` means they cannot be one call. */
export type Agreement = "evidence" | "neutral" | undefined;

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
  /** Time range of one draft, used when its spans are not in the span tree. */
  draftInterval: (draft: T) => Interval | undefined;
}

interface Info {
  key: string;
  adapters: ReadonlySet<string>;
  adapterKey: string;
  interval: Interval | undefined;
  parents: ReadonlySet<string>;
}

interface Candidate {
  a: number;
  b: number;
  related: boolean;
  /** Position of the cluster whose span encloses the other's, when related. */
  outer: number;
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
  const adapters = new Set(c.drafts.map((d) => d.prov.adapter));
  const known = c.spans.map((s) => index.interval(s));
  const fromSpans = hull(known);
  const interval =
    known.some((i) => i === undefined) || fromSpans === undefined
      ? hull(c.drafts.map(rule.draftInterval))
      : fromSpans;
  return {
    key: keyOf(c),
    adapters,
    adapterKey: [...adapters].sort().join("|"),
    interval,
    parents: new Set(c.spans.map((s) => index.parentOf(s) ?? "")),
  };
}

/** Buckets of cluster positions, skipping those where no two members could differ in dialect. */
function bucketsOf(
  count: number,
  keyOfCluster: (i: number) => string,
  infos: readonly Info[],
): number[][] {
  const buckets = new Map<string, number[]>();
  for (let i = 0; i < count; i++) {
    const key = keyOfCluster(i);
    const list = buckets.get(key);
    if (list === undefined) buckets.set(key, [i]);
    else list.push(i);
  }
  return [...buckets.values()].filter(
    (m) => m.length > 1 && new Set(m.map((i) => infos[i]?.adapterKey)).size > 1,
  );
}

/** Best first: enclosed, then overlap, then closest bounds, then same parent, then position (span ids). */
function compare(x: Candidate, y: Candidate): number {
  return (
    Number(y.related) - Number(x.related) ||
    y.iou - x.iou ||
    x.distance - y.distance ||
    Number(y.sameParent) - Number(x.sameParent) ||
    x.a - y.a ||
    x.b - y.b
  );
}

/** Joins the clusters of different dialects that describe one operation (see the file header). */
export function mergeCrossDialect<T extends { prov: Provenance }, F>(
  input: readonly Cluster<T>[],
  index: SpanIndex,
  rule: CrossRule<T, F>,
): Cluster<T>[] {
  // Positions follow the content order, so ties never depend on arrival.
  const clusters = [...input].sort((a, b) => (keyOf(a) < keyOf(b) ? -1 : 1));
  const infos = clusters.map((c) => describe(c, index, rule));
  const facts = clusters.map((c) => rule.facts(c));
  const factOf = (i: number): F => facts[i] as F;
  const n = clusters.length;
  const found = new Map<number, Candidate>();
  const consider = (a: number, b: number, related: boolean): void => {
    const k = pairKey(a, b, n);
    if (found.has(k)) return;
    const [ia, ib] = [infos[a], infos[b]];
    if (ia === undefined || ib === undefined) return;
    if (!disjoint(ia.adapters, ib.adapters)) return;
    const verdict = rule.agree(factOf(a), factOf(b), related);
    if (verdict === undefined) return;
    const [x, y] = [ia.interval, ib.interval];
    const overlap = x === undefined || y === undefined ? 0 : iou(x, y);
    if (!related) {
      const need = verdict === "evidence" ? MIN_IOU_EVIDENCE : MIN_IOU_BARE;
      if (overlap < need) return;
    }
    found.set(k, {
      a: Math.min(a, b),
      b: Math.max(a, b),
      related,
      outer: isEnclosing(
        clusters[a]?.spans ?? [],
        clusters[b]?.spans ?? [],
        index,
        true,
      )
        ? a
        : b,
      iou: overlap,
      distance:
        x === undefined || y === undefined
          ? Infinity
          : Math.abs(x.start - y.start) + Math.abs(x.end - y.end),
      sameParent: [...ia.parents].some((p) => p !== "" && ib.parents.has(p)),
    });
  };
  const nodes: RelatedNode[] = clusters.map((c, i) => ({
    spans: c.spans,
    interval: infos[i]?.interval,
  }));
  for (const members of bucketsOf(
    n,
    (i) => rule.overlapKey(factOf(i)),
    infos,
  )) {
    const sub = members.map((i) => nodes[i] as RelatedNode);
    for (const [p, q] of overlappingPairs(sub)) {
      const [a, b] = [members[p] ?? 0, members[q] ?? 0];
      consider(
        a,
        b,
        isEnclosing(clusters[a]?.spans ?? [], clusters[b]?.spans ?? [], index),
      );
    }
  }
  for (const members of bucketsOf(
    n,
    (i) => rule.relatedKey(factOf(i)),
    infos,
  )) {
    const sub = members.map((i) => nodes[i] as RelatedNode);
    for (const [p, q] of enclosingPairs(sub, index)) {
      consider(members[p] ?? 0, members[q] ?? 0, true);
    }
  }
  const groups = new Groups(n);
  const joined = infos.map((i) => i.adapters);
  // An enclosing call with two enclosed candidates is a wrapper of calls, not a twin of one.
  const inner = new Map<number, number>();
  for (const c of found.values()) {
    if (c.related) inner.set(c.outer, (inner.get(c.outer) ?? 0) + 1);
  }
  const ranked = [...found.values()]
    .filter((c) => !c.related || inner.get(c.outer) === 1)
    .sort(compare);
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
