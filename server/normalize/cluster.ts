/**
 * Clusters of drafts that describe one operation, for the `dedup` stage. A cluster starts as the
 * drafts of one span (span identity: two adapters read the same span) and grows by two rules,
 * both pure functions of the drafts and the span tree of the trace:
 *
 * - nested: a child cluster joins its nearest ancestor cluster (a retriever inside a retriever);
 * - cross dialect: two clusters that no common adapter wrote, of the same operation key, that are
 *   related (one span encloses the other) or overlap in time, join: two instrumentations on one
 *   call. Best matches first, so parallel calls pair up one to one.
 */
import type { Provenance } from "./types";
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
  return [...out.values()];
}

/** Which clusters may nest: a `child` joins its nearest ancestor `parent`. */
export interface NestedRule<T> {
  isChild: (cluster: Cluster<T>) => boolean;
  isParent: (cluster: Cluster<T>) => boolean;
}

/**
 * A child cluster joins its nearest ancestor parent cluster, but only when it is the only child
 * of that parent: a tool that ran two searches keeps both (merging them would drop documents).
 */
export function mergeNested<T>(
  clusters: readonly Cluster<T>[],
  index: SpanIndex,
  rule: NestedRule<T>,
): Cluster<T>[] {
  const ofSpan = new Map<string, number>();
  clusters.forEach((c, i) => c.spans.forEach((s) => ofSpan.set(s, i)));
  const parentOf = new Map<number, number>();
  const children = new Map<number, number>();
  clusters.forEach((c, i) => {
    if (!rule.isChild(c)) return;
    for (const anc of c.spans.flatMap((s) => index.ancestors(s))) {
      const p = ofSpan.get(anc);
      const parent = p === undefined ? undefined : clusters[p];
      if (
        p === undefined ||
        p === i ||
        parent === undefined ||
        !rule.isParent(parent)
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

/** What makes two clusters candidates for the cross-dialect merge. */
export interface CrossRule<T extends { prov: Provenance }> {
  /** Clusters merge only when they share a bucket (e.g. tool name, kind and side). */
  buckets: (cluster: Cluster<T>) => string[];
  interval: (cluster: Cluster<T>) => Interval | undefined;
}

const adaptersOf = <T extends { prov: Provenance }>(
  c: Cluster<T>,
): Set<string> => new Set(c.drafts.map((d) => d.prov.adapter));

const disjoint = (a: ReadonlySet<string>, b: ReadonlySet<string>): boolean =>
  [...a].every((x) => !b.has(x));

/** Relation of two clusters: enclosing spans rank above plain time overlap; 0 means unrelated. */
function relation<T extends { prov: Provenance }>(
  a: Cluster<T>,
  b: Cluster<T>,
  index: SpanIndex,
  rule: CrossRule<T>,
): number {
  const near = overlap(rule.interval(a), rule.interval(b));
  const enclosed = a.spans.some((s) =>
    b.spans.some((t) => index.isAncestor(s, t) || index.isAncestor(t, s)),
  );
  return enclosed ? 2 + near : near;
}

interface Candidate {
  a: number;
  b: number;
  score: number;
}

/** Candidate pairs of one bucket, best first. */
function candidates<T extends { prov: Provenance }>(
  clusters: readonly Cluster<T>[],
  members: readonly number[],
  index: SpanIndex,
  rule: CrossRule<T>,
): Candidate[] {
  const out: Candidate[] = [];
  members.forEach((a, k) => {
    for (const b of members.slice(k + 1)) {
      const ca = clusters[a];
      const cb = clusters[b];
      if (ca === undefined || cb === undefined) continue;
      if (!disjoint(adaptersOf(ca), adaptersOf(cb))) continue;
      const score = relation(ca, cb, index, rule);
      if (score > 0) out.push({ a, b, score });
    }
  });
  return out;
}

/** Joins the clusters of different dialects that describe one operation (see the file header). */
export function mergeCrossDialect<T extends { prov: Provenance }>(
  clusters: readonly Cluster<T>[],
  index: SpanIndex,
  rule: CrossRule<T>,
): Cluster<T>[] {
  const buckets = new Map<string, number[]>();
  clusters.forEach((c, i) => {
    for (const key of rule.buckets(c)) {
      buckets.set(key, [...(buckets.get(key) ?? []), i]);
    }
  });
  const all = [...buckets.values()].flatMap((m) =>
    candidates(clusters, m, index, rule),
  );
  all.sort((x, y) => y.score - x.score || x.a - y.a || x.b - y.b);
  const groups = new Groups(clusters.length);
  const joined = clusters.map((c) => adaptersOf(c));
  for (const { a, b } of all) {
    const [ra, rb] = [groups.find(a), groups.find(b)];
    const [sa, sb] = [joined[ra], joined[rb]];
    if (ra === rb || sa === undefined || sb === undefined || !disjoint(sa, sb))
      continue;
    groups.union(ra, rb);
    const root = groups.find(ra);
    joined[root] = new Set([...sa, ...sb]);
  }
  return collapse(clusters, groups);
}

/** Time range of a cluster from the interval of each of its drafts. */
export function clusterInterval<T>(
  cluster: Cluster<T>,
  of: (draft: T) => Interval | undefined,
): Interval | undefined {
  return hull(cluster.drafts.map(of));
}
