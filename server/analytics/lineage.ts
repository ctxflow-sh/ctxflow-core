/**
 * Lineage of retrieved context items: C4 validity (was the chunk in the index at the time of the
 * retrieval) and C6 source state (was its source still the published one), each with a reason.
 * One TypeScript verdict function, `lineageVerdict`, over the events of the chunk and of its
 * source; the events are read from `span` (observer events from the `obs_*` columns, pipeline
 * events from the ingest step spans and `span_chunk`). Computed at read time with no cache: an
 * event that arrives late changes the verdict of the next call. Pure function of the database: the
 * caller opens the tenant transaction.
 */
import { sql, type SQL } from "drizzle-orm";
import {
  C6_REASON_STATE,
  c6Unavailable,
  LINEAGE_REASON_TEXT,
  LINEAGE_UNLOCKED_BY,
  OBSERVER_LEVELS,
  type C4ReasonCode,
  type C6Coverage,
  type C6ReasonCode,
  type C6State,
  type ItemLineage,
  type LatestSource,
  type ObserverLevel,
  type VersionFacts,
} from "#shared/lineage";
import type { MetricsQuery, Unavailable } from "#shared/metrics";
import { versionKey } from "#shared/version-key";
import type { LedgerContext } from "../ledger";
import { boundKey } from "../trace/keys";
import type { TenantTx } from "../utils/tenant";
import { MemoKey } from "../utils/tx-memo";
import { presentSignals } from "./metrics";
import { agentTurnSpan, inTracesWhere } from "./slice";
import { turnOfRowsCtes } from "./turn-sql";

const jitMemo = new MemoKey<void>();

/** Turns the JIT off for the transaction: compiling the lineage queries costs more than running them. */
export async function withoutJit(tx: TenantTx): Promise<void> {
  await jitMemo.run(tx, "", async () => {
    await tx.execute(sql`select set_config('jit', 'off', true)`);
  });
}

// ---------------------------------------------------------------------------------------------
// Events
// ---------------------------------------------------------------------------------------------

/** A change of one chunk in an index: an observer poll or a pipeline write. Times in microseconds. */
interface IndexEvt {
  /** Ledger `seq` of the span that reported it. */
  seq: number;
  /** Ledger `seq` of the spans that completed it (the chunk span of a pipeline write). */
  extraSeqs: number[];
  indexName: string;
  chunkId: string;
  op: "insert" | "update" | "delete";
  resync: boolean;
  origin: "observer" | "pipeline";
  observedAt: number;
  /** Start of the window the change happened in (`since`, else the poll interval, else the time). */
  windowStart: number;
  sourceId: string | null;
  sourceVersion: string | null;
  sourceHash: string | null;
}

/** A publication of one source seen by an observer or read by the pipeline. */
interface SourceEvt {
  seq: number;
  /** Writer or observer name; empty for a record. */
  sourceName: string;
  sourceId: string;
  kind: "document" | "record";
  op: "insert" | "update" | "delete";
  resync: boolean;
  origin: "observer" | "pipeline";
  level: ObserverLevel;
  observedAt: number;
  windowStart: number;
  sourceHash: string | null;
  version: string | null;
}

/** What a verdict reads about the item. */
interface LineageSubject {
  /** `chunk`, `record`, `resource`, `unverifiable`, `content_mismatch` or `hash_ambiguous`. */
  kind: string;
  /** The chunk id the item stands for. */
  itemRef: string;
  /** `ctxflow.source_id` as the item declares it; null when it declares none. */
  sourceId: string | null;
  /** The bounded key of `sourceId`: the id the source events carry. */
  sourceKey: string | null;
  spanHash: string | null;
  spanVersion: string | null;
  /** Retrieval time in microseconds; null when the retrieval has none. */
  t: number | null;
}

/** What the environment has: whether it records index events (S9) and source reads (S10), and a pipeline. */
interface LineageEnv {
  hasS9: boolean;
  hasS10: boolean;
  /** The environment has pipeline-origin index events: they win over the observer's. */
  pipe: boolean;
  /** First event time of each index name, in microseconds. */
  firstObs: ReadonlyMap<string, number>;
}

/** The result of `lineageVerdict`, before the facts the caller adds (versions, latest). */
interface Verdict {
  validity: ItemLineage["validity"];
  validityReasonCode: C4ReasonCode;
  sourceState: C6State;
  sourceReasonCode: C6ReasonCode;
  publishedHash: string | null;
  publishedVersion: string | null;
  publishedLevel: ObserverLevel | null;
  sourceName: string | null;
  hashOrigin: ItemLineage["hashOrigin"];
  confidence: ItemLineage["confidence"];
  indexNames: string[];
  indexEventSeqs: number[];
  sourceEventSeqs: number[];
  indexEvidenceSeqs: number[];
  sourceEvidenceSeqs: number[];
}

const uniqSorted = (xs: readonly number[]): number[] =>
  [...new Set(xs)].sort((a, b) => a - b);

/** The instant of `t` at the 1 ms floor of OpenTelemetry, write-first on ties: the last instant of its ms. */
const floorTq = (t: number): number => Math.floor(t / 1000) * 1000 + 999;

type Candidate = {
  hash: string | null;
  grp: "cur" | "nxt";
  resync: boolean;
  seq: number;
};

type SourceCode =
  | "source_not_observed"
  | "source_deleted"
  | "version_match"
  | "version_mismatch"
  | "source_level_n1"
  | "no_published_hash"
  | "no_item_hash"
  | "hash_match"
  | "hash_mismatch";

/** Rank of a code in the choice of the published values: deletion first, then mismatches. */
const CODE_RANK: Record<SourceCode, number> = {
  source_deleted: 0,
  hash_mismatch: 1,
  version_mismatch: 1,
  hash_match: 2,
  version_match: 2,
  no_item_hash: 3,
  no_published_hash: 4,
  source_level_n1: 4,
  source_not_observed: 5,
};

/** Per index: validity and reason of C4 and the candidates it gives to C6. */
interface IndexVerdict {
  indexName: string;
  validity: "valid" | "not_valid" | "unknown" | "ambiguous";
  reason: C4ReasonCode;
  cur: IndexEvt | null;
  nxt: IndexEvt | null;
  nxtDecides: boolean;
  curCand: boolean;
  nxtCand: boolean;
  c1Agree: boolean;
  c1Conflict: boolean;
}

/** The last event with `observedAt <= tq` and the first after it (by time, then seq). */
function around(
  events: readonly { observedAt: number; seq: number }[],
  tq: number,
): { cur: number; nxt: number } {
  let cur = -1;
  let nxt = -1;
  events.forEach((e, i) => {
    if (e.observedAt <= tq) {
      const c = cur < 0 ? null : events[cur]!;
      if (
        c === null ||
        e.observedAt > c.observedAt ||
        (e.observedAt === c.observedAt && e.seq > c.seq)
      ) {
        cur = i;
      }
    } else {
      const n = nxt < 0 ? null : events[nxt]!;
      if (
        n === null ||
        e.observedAt < n.observedAt ||
        (e.observedAt === n.observedAt && e.seq < n.seq)
      ) {
        nxt = i;
      }
    }
  });
  return { cur, nxt };
}

/** C4 validity and reason of one index from the events around `tq`. */
function indexValidityOf(
  cur: IndexEvt | null,
  nxt: IndexEvt | null,
  nxtPlay: boolean,
  tq: number,
  firstObs: number,
): Pick<IndexVerdict, "validity" | "reason"> {
  if (cur === null) {
    if (
      tq < firstObs ||
      nxt?.resync === true ||
      (nxt !== null && nxt.op !== "insert")
    ) {
      return { validity: "unknown", reason: "never_observed" };
    }
    if (nxtPlay) {
      return { validity: "ambiguous", reason: "within_poll_window" };
    }
    return { validity: "not_valid", reason: "not_indexed_yet" };
  }
  if (
    nxtPlay &&
    nxt !== null &&
    (cur.op === "delete") !== (nxt.op === "delete")
  ) {
    return {
      validity: "ambiguous",
      reason: nxt.resync ? "resync_gap" : "within_poll_window",
    };
  }
  if (cur.op === "delete") {
    return { validity: "not_valid", reason: "deleted_before_t" };
  }
  return { validity: "valid", reason: "in_interval" };
}

/** C1 agreement of a live index event with the subject (hash, source key and version all match). */
function c1AgreeOf(subject: LineageSubject, cur: IndexEvt): boolean {
  return (
    subject.spanHash !== null &&
    cur.sourceHash === subject.spanHash &&
    (subject.sourceKey === null || cur.sourceId === subject.sourceKey) &&
    (subject.spanVersion === null || cur.sourceVersion === subject.spanVersion)
  );
}

/** C1 conflict of a live index event with the subject (any known field differs). */
function c1ConflictOf(subject: LineageSubject, cur: IndexEvt): boolean {
  return (
    (subject.spanHash !== null &&
      cur.sourceHash !== null &&
      cur.sourceHash !== subject.spanHash) ||
    (subject.sourceKey !== null &&
      cur.sourceId !== null &&
      cur.sourceId !== subject.sourceKey) ||
    (subject.spanVersion !== null &&
      cur.sourceVersion !== null &&
      cur.sourceVersion !== subject.spanVersion)
  );
}

/** C4 of one index (the rules of the per-index step of the old SQL function, unchanged). */
function indexVerdict(
  subject: LineageSubject,
  env: LineageEnv,
  indexName: string,
  events: readonly IndexEvt[],
  tq: number,
): IndexVerdict {
  const { cur: ci, nxt: ni } = around(events, tq);
  const cur = ci < 0 ? null : events[ci]!;
  const nxt = ni < 0 ? null : events[ni]!;
  const firstObs = env.firstObs.get(indexName) ?? Infinity;
  const nxtPlay =
    nxt !== null &&
    ((cur !== null && (nxt.resync || tq >= nxt.windowStart)) ||
      (cur === null && !nxt.resync && tq >= nxt.windowStart));
  const { validity, reason } = indexValidityOf(cur, nxt, nxtPlay, tq, firstObs);
  const sourceOk = (e: IndexEvt): boolean =>
    subject.sourceKey === null ||
    e.sourceId === null ||
    e.sourceId === subject.sourceKey;
  const live = cur !== null && cur.op !== "delete";
  return {
    indexName,
    validity,
    reason,
    cur,
    nxt,
    nxtDecides: validity === "ambiguous" || reason === "not_indexed_yet",
    curCand: live && sourceOk(cur),
    nxtCand:
      nxtPlay && live && nxt !== null && nxt.op !== "delete" && sourceOk(nxt),
    c1Agree: live && c1AgreeOf(subject, cur),
    c1Conflict: live && c1ConflictOf(subject, cur),
  };
}

/** C4 of the item over every index that holds the chunk. */
function c4Of(
  subject: LineageSubject,
  env: LineageEnv,
  events: readonly IndexEvt[],
  tq: number | null,
): {
  validity: Verdict["validity"];
  reason: C4ReasonCode;
  perIndex: IndexVerdict[];
} {
  const fixed = ((): [Verdict["validity"], C4ReasonCode] | null => {
    if (subject.kind === "unverifiable") return ["unknown", "not_verifiable"];
    if (
      subject.kind === "content_mismatch" ||
      subject.kind === "hash_ambiguous"
    ) {
      return ["ambiguous", subject.kind];
    }
    if (subject.kind !== "chunk") return ["unknown", "not_a_chunk"];
    if (tq === null) return ["unknown", "no_retrieval_time"];
    if (!env.hasS9) return ["unknown", "no_index_signal"];
    return null;
  })();
  if (fixed !== null)
    return { validity: fixed[0], reason: fixed[1], perIndex: [] };
  const byIndex = new Map<string, IndexEvt[]>();
  for (const e of events) {
    const list = byIndex.get(e.indexName);
    if (list) list.push(e);
    else byIndex.set(e.indexName, [e]);
  }
  const perIndex = [...byIndex].map(([name, list]) =>
    indexVerdict(subject, env, name, list, tq!),
  );
  if (perIndex.length === 0)
    return { validity: "unknown", reason: "never_observed", perIndex };
  const known = new Set(
    perIndex
      .filter((p) => p.validity === "valid" || p.validity === "not_valid")
      .map((p) => p.validity),
  );
  const firstOf = (v: IndexVerdict["validity"]): C4ReasonCode =>
    perIndex
      .filter((p) => p.validity === v)
      .map((p) => p.reason)
      .sort()[0]!;
  if (known.size > 1)
    return { validity: "ambiguous", reason: "multiple_indexes", perIndex };
  if (perIndex.some((p) => p.validity === "ambiguous")) {
    return { validity: "ambiguous", reason: firstOf("ambiguous"), perIndex };
  }
  if (perIndex.some((p) => p.validity === "valid"))
    return { validity: "valid", reason: "in_interval", perIndex };
  if (perIndex.some((p) => p.validity === "not_valid")) {
    return { validity: "not_valid", reason: firstOf("not_valid"), perIndex };
  }
  return { validity: "unknown", reason: "never_observed", perIndex };
}

/** One source (a writer or an observer) at `cur` and at `nxt`. */
interface SourceRow {
  name: string;
  writer: string;
  cur: SourceEvt | null;
  nxt: SourceEvt | null;
  curCode: SourceCode;
  nxtCode: SourceCode | null;
  nxtPlay: boolean;
}

interface C6Out {
  state: C6State;
  reason: C6ReasonCode;
  hash: string | null;
  version: string | null;
  level: ObserverLevel | null;
  writer: string | null;
  seqs: number[];
}

/** A C6 outcome with no published hash, version, level, writer or seqs. */
function c6None(state: C6State, reason: C6ReasonCode): C6Out {
  return {
    state,
    reason,
    hash: null,
    version: null,
    level: null,
    writer: null,
    seqs: [],
  };
}

/** The C6 outcome fixed before any source is read, or null when the sources decide. */
function c6Gate(
  subject: LineageSubject,
  env: LineageEnv,
  rows: readonly SourceRow[],
  tq: number | null,
): C6Out | null {
  if (subject.kind === "unverifiable") {
    return c6None("unknown", "not_verifiable");
  }
  if (
    subject.kind === "content_mismatch" ||
    subject.kind === "hash_ambiguous"
  ) {
    return c6None("ambiguous", subject.kind);
  }
  if (subject.sourceId === null) return c6None("unknown", "no_source_id");
  if (tq === null) return c6None("unknown", "no_retrieval_time");
  if (!env.hasS10) return c6None("unknown", "no_source_signal");
  if (rows.length === 0) return c6None("unknown", "source_not_observed");
  return null;
}

/** Orders two strings with `<` (code-unit order, not locale). */
function compareStrings(a: string, b: string): number {
  if (a < b) return -1;
  return a > b ? 1 : 0;
}

/** The reason of an `unknown` C6 outcome, by priority among the codes of the sources. */
function unknownReasonOf(codes: ReadonlySet<string>): C6ReasonCode {
  const priority: C6ReasonCode[] = [
    "no_item_hash",
    "no_published_hash",
    "source_level_n1",
  ];
  return priority.find((r) => codes.has(r)) ?? "source_not_observed";
}

/** The combined C6 outcome of the sources of one candidate hash, for one scenario (`flip` names a source taken at `nxt`). */
function combine(
  subject: LineageSubject,
  env: LineageEnv,
  rows: readonly SourceRow[],
  flip: string | null,
  tq: number | null,
): C6Out {
  const gated = c6Gate(subject, env, rows, tq);
  if (gated !== null) return gated;
  const picked = rows.map((r) => {
    const atNxt = r.name === flip && r.nxt !== null && r.nxtCode !== null;
    const evt = atNxt ? r.nxt! : r.cur;
    const code = atNxt ? r.nxtCode! : r.curCode;
    const versioned = code === "version_match" || code === "version_mismatch";
    return {
      row: r,
      code,
      evt,
      key: versioned ? `ver:${evt?.version ?? ""}` : (evt?.sourceHash ?? null),
    };
  });
  const codes = new Set<SourceCode>(picked.map((p) => p.code));
  const hashes = new Set(
    picked
      .filter((p) =>
        [
          "hash_match",
          "hash_mismatch",
          "version_match",
          "version_mismatch",
        ].includes(p.code),
      )
      .map((p) => p.key),
  );
  const ordered = [...picked].sort(
    (a, b) =>
      CODE_RANK[a.code] - CODE_RANK[b.code] ||
      compareStrings(a.row.name, b.row.name),
  );
  const first = ordered[0]!;
  const published = {
    hash: first.key === null || first.key.startsWith("ver:") ? null : first.key,
    version: first.evt?.version ?? null,
    level: first.evt?.level ?? null,
    writer: first.row.writer,
  };
  const seqs = picked.flatMap((p) => (p.evt === null ? [] : [p.evt.seq]));
  const done = (state: C6State, reason: C6ReasonCode): C6Out => ({
    state,
    reason,
    ...published,
    seqs,
  });
  if (codes.has("source_deleted")) return done("stale", "source_deleted");
  if (hashes.size > 1) return done("ambiguous", "multiple_sources");
  if (codes.has("hash_mismatch")) return done("stale", "hash_mismatch");
  if (codes.has("version_mismatch")) return done("stale", "version_mismatch");
  if (codes.has("hash_match")) return done("current", "hash_match");
  if (codes.has("version_match")) return done("current", "version_match");
  return done("unknown", unknownReasonOf(codes));
}

/** The code of one source event against the candidate hash `h` and the effective version of the item. */
function sourceCodeOf(
  e: SourceEvt,
  h: string | null,
  effVersion: string | null,
): SourceCode {
  if (e.op === "delete") return "source_deleted";
  if (
    e.origin === "pipeline" &&
    (e.sourceHash === null || h === null) &&
    e.version !== null &&
    e.version !== "unversioned" &&
    effVersion !== null &&
    effVersion !== "unversioned"
  ) {
    return e.version === effVersion ? "version_match" : "version_mismatch";
  }
  if (e.level === "N1" && e.origin === "observer") return "source_level_n1";
  if (e.sourceHash === null) return "no_published_hash";
  if (h === null) return "no_item_hash";
  return e.sourceHash === h ? "hash_match" : "hash_mismatch";
}

/** The row of one source at `cur` and `nxt` around the instant `tq`. */
function sourceRowOf(
  name: string,
  list: readonly SourceEvt[],
  tq: number,
  codeOf: (e: SourceEvt) => SourceCode,
): SourceRow {
  const { cur: ci, nxt: ni } = around(list, tq);
  const cur = ci < 0 ? null : list[ci]!;
  const nxt = ni < 0 ? null : list[ni]!;
  return {
    name,
    writer: (cur ?? nxt)?.sourceName ?? name,
    cur,
    nxt,
    curCode: cur === null ? "source_not_observed" : codeOf(cur),
    nxtCode: nxt === null ? null : codeOf(nxt),
    nxtPlay:
      cur !== null && nxt !== null && (nxt.resync || tq >= nxt.windowStart),
  };
}

/** C6 of the item for one candidate hash `h`, over every source with its scenarios. */
function c6OfHash(
  subject: LineageSubject,
  env: LineageEnv,
  sources: ReadonlyMap<string, readonly SourceEvt[]>,
  h: string | null,
  effVersion: string | null,
  tq: number | null,
): C6Out {
  const active =
    subject.sourceId !== null &&
    tq !== null &&
    env.hasS10 &&
    !["unverifiable", "content_mismatch", "hash_ambiguous"].includes(
      subject.kind,
    );
  const codeOf = (e: SourceEvt): SourceCode => sourceCodeOf(e, h, effVersion);
  const rows: SourceRow[] = active
    ? [...sources].map(([name, list]) => sourceRowOf(name, list, tq, codeOf))
    : [];
  const base = combine(subject, env, rows, null, tq);
  const flips = rows
    .filter((r) => r.nxtPlay)
    .sort((a, b) => (a.name < b.name ? -1 : 1));
  const scenarios = flips.map((r) => ({
    row: r,
    out: combine(subject, env, rows, r.name, tq),
  }));
  const differing = scenarios.filter((s) => s.out.state !== base.state);
  if (differing.length === 0) return base;
  if (base.state === "ambiguous") return base;
  const flipped = differing[0]!.row;
  return {
    ...base,
    state: "ambiguous",
    reason: flipped.nxt?.resync === true ? "resync_gap" : "within_poll_window",
    seqs: uniqSorted([...base.seqs, ...differing.flatMap((s) => s.out.seqs)]),
  };
}

/** The effective version of the item: its span version, else the version of the latest live index event at or before `tq`. */
function effectiveVersionOf(
  subject: LineageSubject,
  index: readonly IndexEvt[],
  tq: number | null,
): string | null {
  if (subject.spanVersion !== null) return subject.spanVersion;
  if (tq === null) return null;
  const latest = index
    .filter((e) => e.observedAt <= tq && e.op !== "delete")
    .sort((a, b) => b.observedAt - a.observedAt || b.seq - a.seq)[0];
  return latest?.sourceVersion ?? null;
}

/** The candidate hashes of the item: its span hash, else those of the indexes at `cur` then `nxt`, else a null one. */
function candidatesOf(
  subject: LineageSubject,
  perIndex: readonly IndexVerdict[],
): (Candidate & { ord: number })[] {
  if (subject.spanHash !== null) {
    return [
      { hash: subject.spanHash, grp: "cur", resync: false, seq: 0, ord: 0 },
    ];
  }
  const cands: (Candidate & { ord: number })[] = [];
  for (const p of perIndex) {
    if (p.curCand && p.cur)
      cands.push({
        hash: p.cur.sourceHash,
        grp: "cur",
        resync: false,
        seq: p.cur.seq,
        ord: 1,
      });
  }
  for (const p of perIndex) {
    if (p.nxtCand && p.nxt)
      cands.push({
        hash: p.nxt.sourceHash,
        grp: "nxt",
        resync: p.nxt.resync,
        seq: p.nxt.seq,
        ord: 2,
      });
  }
  if (cands.length === 0)
    cands.push({ hash: null, grp: "cur", resync: false, seq: 0, ord: 3 });
  return cands;
}

/** The merged C6 state and reason of the per-candidate outcomes: the first candidate's, or ambiguous when they disagree. */
function mergeCandidateOutcomes(
  outs: readonly { cand: Candidate & { ord: number }; out: C6Out }[],
): { state: C6State; reason: C6ReasonCode } {
  const states = new Set(outs.map((o) => o.out.state));
  if (states.size <= 1) {
    const first = [...outs].sort((a, b) => a.cand.ord - b.cand.ord)[0]!;
    return { state: first.out.state, reason: first.out.reason };
  }
  const amb = outs
    .filter((o) => o.out.state === "ambiguous")
    .map((o) => o.out.reason)
    .sort()[0];
  if (amb !== undefined) return { state: "ambiguous", reason: amb };
  const curStates = new Set(
    outs.filter((o) => o.cand.grp === "cur").map((o) => o.out.state),
  );
  if (curStates.size > 1) {
    return { state: "ambiguous", reason: "multiple_indexes" };
  }
  const resync = outs.some((o) => o.cand.grp === "nxt" && o.cand.resync);
  return {
    state: "ambiguous",
    reason: resync ? "resync_gap" : "within_poll_window",
  };
}

/** The confidence of the verdict: unresolved when unknown, verified when an index agrees with C1 and none conflicts. */
function confidenceOf(
  state: C6State,
  perIndex: readonly IndexVerdict[],
): Verdict["confidence"] {
  if (state === "unknown") return "unresolved";
  const verified =
    perIndex.some((p) => p.c1Agree) && !perIndex.some((p) => p.c1Conflict);
  return verified ? "verified" : "observed";
}

/** Where the hash of the item came from: its span, an index (C1) or nowhere. */
function hashOriginOf(
  subject: LineageSubject,
  perIndex: readonly IndexVerdict[],
): Verdict["hashOrigin"] {
  if (subject.spanHash !== null) return "span";
  const hasCandHash = perIndex.some(
    (p) =>
      (p.curCand && p.cur?.sourceHash != null) ||
      (p.nxtCand && p.nxt?.sourceHash != null),
  );
  return hasCandHash ? "index-c1" : null;
}

/**
 * The lineage verdict of one item at its retrieval time `subject.t`. `index` are the events of the
 * chunk and `sources` those of its source grouped by source name (a record has the single group
 * `""`), both already restricted to the origins that count in the environment.
 */
function lineageVerdict(
  subject: LineageSubject,
  env: LineageEnv,
  index: readonly IndexEvt[],
  sources: ReadonlyMap<string, readonly SourceEvt[]>,
): Verdict {
  const tq = subject.t === null ? null : floorTq(subject.t);
  const c4 = c4Of(subject, env, index, tq);
  const effVersion = effectiveVersionOf(subject, index, tq);
  const cands = candidatesOf(subject, c4.perIndex);
  const outs = cands.map((c) => ({
    cand: c,
    out: c6OfHash(subject, env, sources, c.hash, effVersion, tq),
  }));
  const multiState = new Set(outs.map((o) => o.out.state)).size > 1;
  const first = [...outs].sort((a, b) => a.cand.ord - b.cand.ord)[0]!;
  const { state, reason } = mergeCandidateOutcomes(outs);
  const indexSeqs = uniqSorted(
    c4.perIndex.flatMap((p) => [
      ...(p.cur ? [p.cur.seq, ...p.cur.extraSeqs] : []),
      ...(p.nxtDecides && p.nxt ? [p.nxt.seq, ...p.nxt.extraSeqs] : []),
    ]),
  );
  const candSeqs = multiState
    ? outs.map((o) => o.cand.seq).filter((s) => s > 0)
    : [];
  const sourceSeqs = uniqSorted(outs.flatMap((o) => o.out.seqs));
  return {
    validity: c4.validity,
    validityReasonCode: c4.reason,
    sourceState: state,
    sourceReasonCode: reason,
    publishedHash: first.out.hash,
    publishedVersion: first.out.version,
    publishedLevel: first.out.level,
    sourceName: first.out.writer,
    hashOrigin: hashOriginOf(subject, c4.perIndex),
    confidence: confidenceOf(state, c4.perIndex),
    indexNames: [...new Set(c4.perIndex.map((p) => p.indexName))].sort(),
    indexEventSeqs: uniqSorted([...indexSeqs, ...candSeqs]),
    sourceEventSeqs: sourceSeqs,
    indexEvidenceSeqs: uniqSorted([...indexSeqs, ...candSeqs]),
    sourceEvidenceSeqs: sourceSeqs,
  };
}

// ---------------------------------------------------------------------------------------------
// Loading the events from `span`
// ---------------------------------------------------------------------------------------------

/** One `span_chunk` row of an ingest step, as read by `loadIndexEvents`. */
type IndexWriteRow = {
  seq: number;
  trace_id: string;
  span_id: string;
  step_kind: string;
  service_name: string | null;
  chunk_id: string;
  at: number;
  source_id: string | null;
  source_version: string | null;
  source_hash: string | null;
};

/** The C1 keys of an index write: none for a delete, its own when it names a source, else those of the `ingest.chunk` span. */
function mergedSourceKeys(
  r: IndexWriteRow,
  known: IndexWriteRow | undefined,
): { id: string | null; version: string | null; hash: string | null } {
  if (r.step_kind === "delete") return { id: null, version: null, hash: null };
  if (r.source_id !== null) {
    return { id: r.source_id, version: r.source_version, hash: r.source_hash };
  }
  return {
    id: known?.source_id ?? null,
    version: known?.source_version ?? null,
    hash: known?.source_hash ?? null,
  };
}

/** The operation of an index write: a delete, an update of a chunk already seen, else an insert. */
function indexOpOf(stepKind: string, seen: boolean): IndexEvt["op"] {
  if (stepKind === "delete") return "delete";
  return seen ? "update" : "insert";
}

/**
 * The index events of these chunks: the pipeline writes (observer events are not read) and deletes (`span_chunk` of an `ingest.upsert`
 * or `ingest.delete` span, completed with the C1 keys of the `ingest.chunk` span that named the
 * chunk). In a pipeline environment only the pipeline events count. The latest version of each
 * span only. By chunk id.
 */
async function loadIndexEvents(
  tx: TenantTx,
  chain: LedgerContext,
  chunkIds: readonly string[],
  hasS9: boolean,
): Promise<Map<string, IndexEvt[]>> {
  const out = new Map<string, IndexEvt[]>();
  if (chunkIds.length === 0) return out;
  const ids = [...new Set(chunkIds)];
  const push = (e: IndexEvt): void => {
    const list = out.get(e.chunkId);
    if (list) list.push(e);
    else out.set(e.chunkId, [e]);
  };
  if (!hasS9) return out;
  const rows = await tx.execute<IndexWriteRow>(sql`
    select distinct on (s.trace_id, s.span_id, c.chunk_id)
           s.seq, s.trace_id, s.span_id, s.step_kind, s.service_name, c.chunk_id,
           (extract(epoch from s.ended_at) * 1000000)::float8 as at,
           s.step_source_id as source_id, s.step_version_label as source_version,
           s.step_version_hash as source_hash
    from span_chunk c join span s on s.id = c.span_id
    where c.tenant_id = ${chain.tenantId} and c.project_id = ${chain.projectId}
      and c.environment_id = ${chain.environmentId}
      and c.chunk_id in (${sql.join(
        ids.map((i) => sql`${i}`),
        sql`, `,
      )})
      and s.step_kind in ('chunk', 'upsert', 'delete')
    order by s.trace_id, s.span_id, c.chunk_id, s.seq desc`);
  const chunkSpans = new Map<string, (typeof rows)[number]>();
  for (const r of rows)
    if (r.step_kind === "chunk")
      chunkSpans.set(`${r.trace_id}\0${r.chunk_id}`, r);
  const seen = new Set<string>();
  const writes = rows
    .filter((r) => r.step_kind !== "chunk")
    .sort((a, b) => a.at - b.at || a.seq - b.seq);
  for (const r of writes) {
    const known =
      r.step_kind === "upsert"
        ? chunkSpans.get(`${r.trace_id}\0${r.chunk_id}`)
        : undefined;
    const merged = mergedSourceKeys(r, known);
    const key = r.chunk_id;
    const op = indexOpOf(r.step_kind, seen.has(key));
    if (op !== "delete") seen.add(key);
    push({
      seq: Number(r.seq),
      extraSeqs: known === undefined ? [] : [known.seq],
      indexName: r.service_name ?? "",
      chunkId: r.chunk_id,
      op,
      resync: false,
      origin: "pipeline",
      observedAt: r.at,
      windowStart: r.at,
      sourceId: merged.id === null ? null : boundKey(merged.id),
      sourceVersion: merged.version,
      sourceHash: merged.hash,
    });
  }
  return out;
}

/** First event time of each of these index names (any chunk), in microseconds. */
async function loadFirstObserved(
  tx: TenantTx,
  chain: LedgerContext,
  indexNames: readonly string[],
  hasS9: boolean,
): Promise<Map<string, number>> {
  const out = new Map<string, number>();
  if (indexNames.length === 0) return out;
  const names = [...new Set(indexNames)];
  const list = sql.join(
    names.map((n) => sql`${n}`),
    sql`, `,
  );
  if (!hasS9) return out;
  const rows = await tx.execute<{ name: string; first: number }>(sql`
    select s.service_name as name, min(extract(epoch from s.ended_at) * 1000000)::float8 as first
    from span s
    where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
      and s.environment_id = ${chain.environmentId} and s.service_name in (${list})
      and s.step_kind in ('upsert', 'delete')
    group by 1`);
  for (const r of rows) out.set(r.name, Number(r.first));
  return out;
}

/** The pipeline source events of documents: their parses and deletes (`ingest.*` steps with `step_source_id`). */
async function loadDocumentSourceEvents(
  tx: TenantTx,
  chain: LedgerContext,
  list: SQL,
): Promise<SourceEvt[]> {
  const base = sql`s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId} and s.environment_id = ${chain.environmentId}`;
  const rows = await tx.execute<{
    seq: number;
    step_kind: string;
    service_name: string | null;
    source_id: string;
    at: number;
    hash: string | null;
    version: string | null;
  }>(sql`
    select distinct on (s.trace_id, s.span_id)
           s.seq, s.step_kind, s.service_name, s.step_source_id as source_id,
           (extract(epoch from s.ended_at) * 1000000)::float8 as at,
           s.step_version_hash as hash, s.step_version_label as version
    from span s
    where ${base} and s.step_kind in ('parse', 'delete') and s.status <> 'error'
      and s.step_source_id in (${list})
      and (s.step_kind = 'parse' or not exists (select 1 from span_chunk c where c.span_id = s.id))
    order by s.trace_id, s.span_id, s.seq desc`);
  const events: SourceEvt[] = [];
  for (const r of rows) {
    const del = r.step_kind === "delete";
    if (!del && r.hash === null && r.version === null) continue;
    events.push({
      seq: Number(r.seq),
      sourceName: r.service_name ?? "",
      sourceId: boundKey(r.source_id),
      kind: "document",
      op: del ? "delete" : "update",
      resync: false,
      origin: "pipeline",
      level: !del && r.hash !== null ? "N2" : "N1",
      observedAt: r.at,
      windowStart: r.at,
      sourceHash: del ? null : r.hash,
      version: del ? null : r.version,
    });
  }
  return events;
}

/** The pipeline source events of records: their writes (`data.write` spans with an output record ref). */
async function loadRecordSourceEvents(
  tx: TenantTx,
  chain: LedgerContext,
  list: SQL,
): Promise<SourceEvt[]> {
  const rows = await tx.execute<{
    seq: number;
    service_name: string | null;
    ref: string;
    at: number;
    version: string | null;
  }>(sql`
    select distinct on (s.trace_id, s.span_id, r.artifact_ref)
           s.seq, s.service_name, r.artifact_ref as ref,
           (extract(epoch from s.ended_at) * 1000000)::float8 as at, r.version_label as version
    from span_artifact_ref r join span s on s.id = r.span_id
    where r.tenant_id = ${chain.tenantId} and r.project_id = ${chain.projectId}
      and r.environment_id = ${chain.environmentId} and r.artifact_kind = 'record'
      and r.direction = 'output' and r.artifact_ref in (${list})
      and s.obs_kind = 'record_write' and s.status <> 'error'
    order by s.trace_id, s.span_id, r.artifact_ref, s.seq desc`);
  return rows.map((r) => ({
    seq: Number(r.seq),
    sourceName: r.service_name ?? "",
    sourceId: r.ref,
    kind: "record",
    op: "update",
    resync: false,
    origin: "pipeline",
    level: "N1",
    observedAt: r.at,
    windowStart: r.at,
    sourceHash: null,
    version: r.version,
  }));
}

/**
 * The source events of these source keys and kind: observer events (`obs_kind = 'source_event'`)
 * the reads and deletes of the ingest steps (`step_source_id`) and the
 * writes of records (`data.write`). Grouped by source id, then by source name (`""` for a record).
 */
async function loadSourceEvents(
  tx: TenantTx,
  chain: LedgerContext,
  sourceKeys: readonly string[],
  kind: "document" | "record",
  hasS10: boolean,
): Promise<Map<string, Map<string, SourceEvt[]>>> {
  const out = new Map<string, Map<string, SourceEvt[]>>();
  if (sourceKeys.length === 0) return out;
  const keys = [...new Set(sourceKeys)];
  const list = sql.join(
    keys.map((k) => sql`${k}`),
    sql`, `,
  );
  const push = (e: SourceEvt): void => {
    const bySource = out.get(e.sourceId) ?? new Map<string, SourceEvt[]>();
    const name = e.kind === "record" ? "" : e.sourceName;
    const events = bySource.get(name) ?? [];
    events.push(e);
    bySource.set(name, events);
    out.set(e.sourceId, bySource);
  };
  if (!hasS10) return out;
  const events =
    kind === "document"
      ? await loadDocumentSourceEvents(tx, chain, list)
      : await loadRecordSourceEvents(tx, chain, list);
  for (const e of events) push(e);
  return out;
}

// ---------------------------------------------------------------------------------------------
// Items and their verdicts
// ---------------------------------------------------------------------------------------------

/** An item as the turn page and the slice read it: what `span_document` holds plus where and when it was retrieved. */
export interface LineageItem {
  /** `chunk`, `record` or `resource` (the item kind). */
  kind: string;
  itemRef: string;
  verifiable: boolean;
  declared: Record<string, string> | null;
  /** Retrieval start in microseconds (the call's start, else the turn's); null when neither exists. */
  t: number | null;
  tOrigin: "tool_call" | "turn" | null;
}

const DECLARED_ID = "ctxflow.source_id";
const DECLARED_VERSION = "ctxflow.source_version";
const DECLARED_HASH = "ctxflow.source_hash";

const declaredOf = (
  d: Record<string, string> | null,
  key: string,
): string | null => {
  const v = d?.[key];
  return v === undefined || v === "" ? null : v;
};

/** The event kind an item reads: records read the record series, any other item the document one. */
const eventKindOf = (kind: string): "document" | "record" =>
  kind === "record" ? "record" : "document";

/** The environment facts a verdict needs, read once per call. */
async function lineageEnv(
  tx: TenantTx,
  chain: LedgerContext,
  chunkEvents: ReadonlyMap<string, readonly IndexEvt[]>,
  signals: { hasS9: boolean; hasS10: boolean },
): Promise<LineageEnv> {
  // Observer events are not read: the signals are the pipeline's own events.
  const names = [...chunkEvents.values()].flatMap((l) =>
    l.map((e) => e.indexName),
  );
  return {
    ...signals,
    pipe: signals.hasS9 || signals.hasS10,
    firstObs: await loadFirstObserved(tx, chain, names, signals.hasS9),
  };
}

/** One evaluated item: its subject, its verdict and the newest event of its source. */
export interface EvaluatedItem {
  subject: LineageSubject;
  verdict: Verdict;
  /** The newest source event (any time), for the `latest` field. */
  latest: SourceEvt | null;
}

/**
 * The verdicts of these items. Events are read once for all of them: the index events of their
 * chunks, then the source events of their sources.
 */
export async function evaluateItems(
  tx: TenantTx,
  chain: LedgerContext,
  items: readonly LineageItem[],
): Promise<EvaluatedItem[]> {
  if (items.length === 0) return [];
  await withoutJit(tx);
  // S9 (index writes) and S10 (source reads) are read from `span`, each on its own.
  const present = await presentSignals(tx, chain);
  const signals = {
    hasS9: present.has("S9"),
    hasS10: present.has("S10"),
  };
  const chunkIds = items
    .filter((i) => i.kind === "chunk")
    .map((i) => i.itemRef);
  const chunkEvents = await loadIndexEvents(tx, chain, chunkIds, signals.hasS9);
  const env = await lineageEnv(tx, chain, chunkEvents, signals);
  // Source key: the declared id, else the one an index event of the chunk gave before t.
  const subjects: LineageSubject[] = items.map((i) => {
    const declaredId = declaredOf(i.declared, DECLARED_ID);
    let sourceId = declaredId;
    let sourceKey = declaredId === null ? null : boundKey(declaredId);
    if (sourceKey === null && i.t !== null && i.kind === "chunk") {
      const tq = floorTq(i.t);
      const hit = (chunkEvents.get(i.itemRef) ?? [])
        .filter(
          (e) => e.observedAt <= tq && e.op !== "delete" && e.sourceId !== null,
        )
        .sort((a, b) => b.observedAt - a.observedAt || b.seq - a.seq)[0];
      if (hit?.sourceId != null) {
        sourceKey = hit.sourceId;
        sourceId = hit.sourceId;
      }
    }
    return {
      kind: i.verifiable ? i.kind : "unverifiable",
      itemRef: i.itemRef,
      sourceId,
      sourceKey,
      spanHash: declaredOf(i.declared, DECLARED_HASH),
      spanVersion: declaredOf(i.declared, DECLARED_VERSION),
      t: i.t,
    };
  });
  const sourcesOf = new Map<
    "document" | "record",
    Map<string, Map<string, SourceEvt[]>>
  >();
  for (const kind of ["document", "record"] as const) {
    // The spans keep the source id as declared; the verdict looks it up by its bounded key.
    const keys = subjects.flatMap((s, n) =>
      s.sourceKey !== null && eventKindOf(items[n]!.kind) === kind
        ? [s.sourceKey, ...(s.sourceId === null ? [] : [s.sourceId])]
        : [],
    );
    sourcesOf.set(
      kind,
      await loadSourceEvents(tx, chain, keys, kind, signals.hasS10),
    );
  }
  return subjects.map((subject, n) => {
    const kind = eventKindOf(items[n]!.kind);
    const sources =
      subject.sourceKey === null
        ? new Map<string, SourceEvt[]>()
        : (sourcesOf.get(kind)?.get(subject.sourceKey) ??
          new Map<string, SourceEvt[]>());
    const verdict = lineageVerdict(
      subject,
      env,
      chunkEvents.get(subject.itemRef) ?? [],
      sources,
    );
    const latest =
      env.hasS10 && subject.sourceKey !== null
        ? ([...sources.values()]
            .flat()
            .sort((a, b) => b.observedAt - a.observedAt || b.seq - a.seq)[0] ??
          null)
        : null;
    return { subject, verdict, latest };
  });
}

/** The unlock text of an `unknown` verdict; null for any other state. */
function unlockedBy(
  state: string,
  code: C4ReasonCode | C6ReasonCode,
): string | null {
  return state === "unknown" ? (LINEAGE_UNLOCKED_BY[code] ?? null) : null;
}

const isoOfMicros = (t: number): string =>
  new Date(Math.round(t / 1000)).toISOString();

/** The version and hash that a source event publishes (none for a delete, no hash at level N1). */
function publishedOf(e: SourceEvt): {
  version: string | null;
  hash: string | null;
} {
  const deleted = e.op === "delete";
  return {
    version: deleted ? null : e.version,
    hash: deleted || e.level === "N1" ? null : e.sourceHash,
  };
}

/** The newest source event as `LatestSource`; null when the source was never observed. */
function latestOf(
  versionFacts: VersionFacts | null,
  e: SourceEvt | null,
): LatestSource | null {
  if (e === null) return null;
  const deleted = e.op === "delete";
  const published = publishedOf(e);
  return {
    version: published.version,
    versionFacts,
    hash: published.hash,
    observedAt: isoOfMicros(e.observedAt),
    deleted,
    level: e.level,
  };
}

/** The wire lineage of an evaluated item. `versionFacts` gives the facts of a version key in the series of the item's source. */
export function toItemLineage(
  item: LineageItem,
  ev: EvaluatedItem,
  versionFacts: (key: string | null) => VersionFacts | null,
  looksUp: boolean,
): ItemLineage {
  const v = ev.verdict;
  const latestPublished = ev.latest === null ? null : publishedOf(ev.latest);
  if (C6_REASON_STATE[v.sourceReasonCode] !== v.sourceState) {
    throw new Error(
      `lineage: reason ${v.sourceReasonCode} does not give state ${v.sourceState}`,
    );
  }
  return {
    t: item.t === null ? null : isoOfMicros(item.t),
    tOrigin: item.tOrigin,
    validity: v.validity,
    validityReasonCode: v.validityReasonCode,
    validityReason: LINEAGE_REASON_TEXT[v.validityReasonCode],
    validityUnlockedBy: unlockedBy(v.validity, v.validityReasonCode),
    sourceState: v.sourceState,
    sourceReasonCode: v.sourceReasonCode,
    sourceReason: LINEAGE_REASON_TEXT[v.sourceReasonCode],
    sourceUnlockedBy: unlockedBy(v.sourceState, v.sourceReasonCode),
    published: {
      sourceName: v.sourceName,
      hash: v.publishedHash,
      version: v.publishedVersion,
      versionFacts: versionFacts(
        versionKey(v.publishedVersion, v.publishedHash),
      ),
      level: v.publishedLevel,
    },
    hashOrigin: v.hashOrigin,
    versionsLookedUp: looksUp,
    latest: latestOf(
      latestPublished === null
        ? null
        : versionFacts(
            versionKey(latestPublished.version, latestPublished.hash),
          ),
      ev.latest,
    ),
    confidence: v.confidence,
    indexNames: v.indexNames,
    indexEventIds: v.indexEventSeqs,
    sourceEventIds: v.sourceEventSeqs,
    evidenceIds: uniqSorted([...v.indexEvidenceSeqs, ...v.sourceEvidenceSeqs]),
  };
}

// ---------------------------------------------------------------------------------------------
// C6 over a slice
// ---------------------------------------------------------------------------------------------

/** Scope of a C6 availability check: a slice (window, agent) of the environment. */
export type C6Scope = Pick<MetricsQuery, "from" | "to" | "agent">;

/** Row of the grouped C6 aggregate. */
interface C6Tally {
  stale: number;
  current: number;
  ambiguous: number;
  total: number;
  knownByLevel: Record<ObserverLevel, number>;
  unknown: Map<C6ReasonCode, number>;
}

function emptyTally(): C6Tally {
  return {
    stale: 0,
    current: 0,
    ambiguous: 0,
    total: 0,
    knownByLevel: { N1: 0, N2: 0 },
    unknown: new Map(),
  };
}

/** Adds one item of state `state` and reason `reason` to the tally. */
function tally(t: C6Tally, ev: EvaluatedItem): void {
  const { sourceState, sourceReasonCode, publishedLevel } = ev.verdict;
  t.total += 1;
  if (sourceState === "unknown") {
    t.unknown.set(sourceReasonCode, (t.unknown.get(sourceReasonCode) ?? 0) + 1);
  } else if (sourceState === "ambiguous") t.ambiguous += 1;
  else {
    t[sourceState] += 1;
    if (publishedLevel !== null && OBSERVER_LEVELS.includes(publishedLevel))
      t.knownByLevel[publishedLevel] += 1;
  }
}

/** The unknown items by reason, most frequent first, with the text and what unlocks each. */
function toUnknown(
  unknown: ReadonlyMap<C6ReasonCode, number>,
): C6Coverage["unknown"] {
  return [...unknown]
    .sort(([a, x], [b, y]) => y - x || a.localeCompare(b))
    .map(([reasonCode, count]) => ({
      reasonCode,
      reason: LINEAGE_REASON_TEXT[reasonCode],
      count,
      unlockedBy: LINEAGE_UNLOCKED_BY[reasonCode] ?? null,
    }));
}

/** A source served stale in the slice: the turns it was served in and whether it was deleted. */
interface StaleSource {
  sourceId: string;
  turns: number;
  deleted: boolean;
}

/** C6 of a slice: the figures of the metric and what is known. */
export interface C6Aggregate {
  /** Items with state `stale`. */
  stale: number;
  /** Items with state `current`. */
  current: number;
  coverage: C6Coverage;
  /** With `staleTraces`: the traces that hold a turn with a stale item. Null when not asked for. */
  staleTraces: string[] | null;
  /** With `staleSources`: the sources served stale, most turns first, at most that many, and how many there are. Null when not asked for. */
  staleSources: { rows: StaleSource[]; total: number } | null;
  /** With `turnCounts`: the turns with an item of known state, those with a stale one, and both per UTC day. Null when not asked for. */
  turnCounts: {
    known: number;
    stale: number;
    byDay: { day: string; known: number; stale: number }[];
  } | null;
}

/** A retrieved item of the slice with its turn. */
interface SliceItem extends LineageItem {
  turn: string;
  traceId: string;
  occurredAt: string;
}

/** The most items of a slice a C6 aggregate evaluates; the coverage says when the slice has more. */
const MAX_C6_ITEMS = 20_000;

/** A document item of a tool span, as the slice and probe queries return it. */
type ItemRow = {
  trace_id: string;
  /** The agent turn span of the call's turn; null when the trace is the turn. */
  turn_span: string | null;
  item_ref: string;
  kind: string;
  verifiable: boolean;
  declared: Record<string, string> | null;
  t: number | null;
  started_at: string | null;
};

/** The slice item of a row of the slice or probe query. */
function itemOf(r: ItemRow): SliceItem {
  return {
    kind: r.kind,
    itemRef: r.item_ref,
    verifiable: r.verifiable,
    declared: r.declared,
    t: r.t,
    tOrigin: r.t === null ? null : "tool_call",
    traceId: r.trace_id,
    turn: `${r.trace_id}\0${r.turn_span ?? ""}`,
    occurredAt: r.started_at ?? "",
  };
}

/** Narrows the span alias `s` to the tool spans of the scope: window, tool carrier and agent. */
function toolSpansOf(chain: LedgerContext, query: C6Scope): SQL {
  const from = query.from ?? null;
  const to = query.to ?? null;
  const { agent } = query;
  const inAgent =
    agent === undefined
      ? sql``
      : sql`and ${inTracesWhere(chain, {}, sql.raw("s.trace_id"), (m) => agentTurnSpan(m, agent))}`;
  return sql`s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
        and s.environment_id = ${chain.environmentId}
        and (${from}::timestamptz is null or s.received_at >= ${from}::timestamptz)
        and (${to}::timestamptz is null or s.received_at < ${to}::timestamptz)
        and (s.tool_name is not null or s.tool_kind is not null)
        ${inAgent}`;
}

/** The spans (alias `s`) the agent turns are read from: the slice window, in the traces of `newest`. */
function turnScopeOf(chain: LedgerContext, query: C6Scope): SQL {
  return sql`s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
        and s.environment_id = ${chain.environmentId}
        and (${query.from ?? null}::timestamptz is null or s.received_at >= ${query.from ?? null}::timestamptz)
        and (${query.to ?? null}::timestamptz is null or s.received_at < ${query.to ?? null}::timestamptz)
        and s.trace_id in (select r.trace_id from newest r)`;
}

/**
 * The retrieved items of the slice: one per (turn, chunk), read from `span_document` of the tool
 * spans of the window, narrowed first by window and agent through the activity index. The turn of an
 * item is the turn of its call (`turnOfRowsCtes`, the rule of `windowTurnCtes`), the time its call's start. The read
 * keeps the NEWEST items: when the slice has more than `limit`, `truncated` is true.
 */
async function sliceItems(
  tx: TenantTx,
  chain: LedgerContext,
  query: C6Scope,
  limit: number,
): Promise<{ items: SliceItem[]; truncated: boolean }> {
  const rows = await tx.execute<ItemRow & { calls_cut: boolean }>(sql`
    with calls as materialized (
      select distinct on (s.trace_id, s.span_id) s.id, s.seq, s.tenant_id, s.project_id,
             s.environment_id, s.trace_id, s.span_id, s.started_at
      from span s
      where ${toolSpansOf(chain, query)}
      order by s.trace_id, s.span_id, s.seq desc),
    newest as materialized (
      select * from calls c order by c.started_at desc nulls last, c.id desc limit ${CALLS_PER_ITEM_BUDGET * limit + 1}),
    ${turnOfRowsCtes("newest", "id", turnScopeOf(chain, query))},
    items as (
      select distinct on (c.trace_id, c.turn_span, d.item_ref) c.trace_id, c.turn_span, d.item_ref, d.kind, d.verifiable,
             d.declared, (extract(epoch from c.started_at) * 1000000)::float8 as t,
             c.started_at::text as started_at, c.started_at as sort_at, c.id
      from turned c join span_document d on d.span_id = c.id
      order by c.trace_id, c.turn_span, d.item_ref, (d.declared ->> 'ctxflow.source_id' is null), c.id)
    select items.*, (select count(*) from newest) > ${CALLS_PER_ITEM_BUDGET * limit} as calls_cut
    from items order by sort_at desc nulls last, id desc limit ${limit + 1}`);
  // Cut either way: more items than the cap, or more tool spans than the read looks at.
  const truncated = rows.length > limit || rows.some((r) => r.calls_cut);
  return {
    truncated,
    items: rows.slice(0, limit).map(itemOf),
  };
}

/** Tool spans one evaluated item may cost: the read looks at this many times the item cap, newest first. */
const CALLS_PER_ITEM_BUDGET = 4;

/**
 * C6 of the retrieved items of the environment in the slice (`from` inclusive, `to` exclusive on
 * the arrival of the tool spans, agent): one item per (turn, chunk), the turn being the agent turn of the call (or the trace when it has none).
 */
export async function c6Aggregate(
  tx: TenantTx,
  chain: LedgerContext,
  query: C6Scope,
  options: {
    staleSources?: number;
    turnCounts?: boolean;
    staleTraces?: boolean;
  } = {},
): Promise<C6Aggregate> {
  const { items, truncated } = await sliceItems(tx, chain, query, MAX_C6_ITEMS);
  const evaluated = await evaluateItems(tx, chain, items);
  const t = emptyTally();
  const sources = new Set<string>();
  const knownSources = new Set<string>();
  const staleBy = new Map<string, { turns: Set<string>; deleted: boolean }>();
  const turnsKnown = new Set<string>();
  const turnsStale = new Set<string>();
  const tracesStale = new Set<string>();
  const days = new Map<string, { known: Set<string>; stale: Set<string> }>();
  evaluated.forEach((ev, n) => {
    const item = items[n]!;
    tally(t, ev);
    const key = ev.subject.sourceKey ?? ev.subject.sourceId;
    if (ev.subject.sourceId !== null && key !== null) sources.add(key);
    const known =
      ev.verdict.sourceState === "current" ||
      ev.verdict.sourceState === "stale";
    if (known && key !== null) knownSources.add(key);
    if (known) turnsKnown.add(item.turn);
    if (ev.verdict.sourceState === "stale") {
      turnsStale.add(item.turn);
      tracesStale.add(item.traceId);
      const id = ev.subject.sourceId;
      if (id !== null) {
        const cur = staleBy.get(id) ?? {
          turns: new Set<string>(),
          deleted: false,
        };
        cur.turns.add(item.turn);
        cur.deleted =
          cur.deleted || ev.verdict.sourceReasonCode === "source_deleted";
        staleBy.set(id, cur);
      }
    }
    if (known && item.occurredAt !== "") {
      const day = new Date(item.occurredAt).toISOString().slice(0, 10);
      const d = days.get(day) ?? {
        known: new Set<string>(),
        stale: new Set<string>(),
      };
      d.known.add(item.turn);
      if (ev.verdict.sourceState === "stale") d.stale.add(item.turn);
      days.set(day, d);
    }
  });
  const staleList = [...staleBy]
    .map(([sourceId, v]) => ({
      sourceId,
      turns: v.turns.size,
      deleted: v.deleted,
    }))
    .sort((a, b) => b.turns - a.turns || (a.sourceId < b.sourceId ? -1 : 1));
  return {
    stale: t.stale,
    current: t.current,
    coverage: {
      total: t.total,
      known: t.stale + t.current,
      ambiguous: t.ambiguous,
      unknown: toUnknown(t.unknown),
      knownByLevel: t.knownByLevel,
      sources: { known: knownSources.size, retrieved: sources.size },
      truncated,
    },
    staleTraces: options.staleTraces ? [...tracesStale] : null,
    staleSources:
      options.staleSources === undefined
        ? null
        : {
            rows: staleList.slice(0, options.staleSources),
            total: staleList.length,
          },
    turnCounts: options.turnCounts
      ? {
          known: turnsKnown.size,
          stale: turnsStale.size,
          byDay: [...days]
            .sort(([a], [b]) => (a < b ? -1 : 1))
            .map(([day, d]) => ({
              day,
              known: d.known.size,
              stale: d.stale.size,
            })),
        }
      : null,
  };
}

/** Retrieved items the availability probe evaluates before it falls back to the full aggregate. */
const PROBE_ITEMS = 500;

/**
 * The newest retrieved items of the scope by arrival, no more than `limit`, without resolving
 * versions: enough to find ONE item with a known state.
 */
async function probeItems(
  tx: TenantTx,
  chain: LedgerContext,
  query: C6Scope,
  limit: number,
): Promise<SliceItem[]> {
  const rows = await tx.execute<ItemRow>(sql`
    select distinct on (s.trace_id, d.item_ref) s.trace_id, null::text as turn_span, d.item_ref, d.kind, d.verifiable, d.declared,
           (extract(epoch from s.started_at) * 1000000)::float8 as t, s.started_at::text as started_at
    from (
      select s.id, s.trace_id, s.started_at, s.received_at from span s
      where ${toolSpansOf(chain, query)}
      order by s.received_at desc limit ${limit * 2}) s
    join span_document d on d.span_id = s.id
    order by s.trace_id, d.item_ref, (d.declared ->> 'ctxflow.source_id' is null), s.id
    limit ${limit + 1}`);
  return rows.slice(0, limit).map(itemOf);
}

/**
 * Why C6 cannot be shown in the scope, or null when some retrieved item has a known state. It is an
 * existence probe: it evaluates the newest {@link PROBE_ITEMS} items and answers at the first known
 * one. Only when none of them is known and the scope holds more does it read the full aggregate.
 */
export async function c6Availability(
  tx: TenantTx,
  chain: LedgerContext,
  scope: C6Scope,
): Promise<Unavailable | null> {
  const items = await probeItems(tx, chain, scope, PROBE_ITEMS);
  const evaluated = await evaluateItems(tx, chain, items);
  if (
    evaluated.some(
      (e) =>
        e.verdict.sourceState === "current" ||
        e.verdict.sourceState === "stale",
    )
  )
    return null;
  // Nothing known among the newest: the full aggregate gives the reason (and may find an older one).
  const agg = await c6Aggregate(tx, chain, scope);
  return c6Unavailable(agg.coverage);
}
