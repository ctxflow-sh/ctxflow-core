/**
 * State of a version of an artifact at a time, from the writes the spans declare (no state table).
 * A write is an output of a span that names artifacts (a step or an `ingest.*` span), at the end of
 * the span, else its start; a delete is an input of an `ingest.delete` span. Outputs of a failed
 * span are not writes. Narrowed by the artifacts asked for (index `span_artifact_ref_artifact_idx`),
 * then computed in TypeScript.
 *
 * With `W` the writes at or before the time `t` (the 1 ms floor: the whole millisecond counts) and
 * `last` the last write of the node's version in `W`:
 *   no version                                              unknown  no_version
 *   no write of the version in `W`                          unknown  not_written_before_read
 *   a delete at or after `last`                             stale    deleted
 *   a write after `last` of another comparable version      stale    newer_version
 *   another write at or after `last` that is not comparable
 *     or a comparable one at the same instant               unknown  unclear_later_write
 *   otherwise                                               current  latest_at_read
 * Comparable: both labels (`v:`) or both hashes (`h:`).
 */
import { sql } from "drizzle-orm";
import { z } from "zod";
import type { AtRead } from "#shared/provenance";
import type { LedgerContext } from "../ledger";
import { dbOf, type Tx } from "../utils/tenant";
import { chainFilter, spanChainFilter } from "../trace/trace.repo";
import { ISO, versionKeyOf } from "./step-lineage.repo";

/** Most artifacts judged in one read. */
const MAX_JUDGED = 500;

/** A version to judge: the artifact and the version key (`''`: no version). */
export interface StateNode {
  key: string;
  kind: string;
  ref: string;
  versionKey: string;
}

interface Write {
  isDelete: boolean;
  /** Microseconds since the epoch. */
  at: bigint;
  iso: string;
  seq: number;
  versionKey: string;
  stepSpanRef: string;
  /** `step_kind` of the span that wrote. */
  stepKind: string;
  /** `service.name` of the span: who wrote. */
  service: string;
}

const writeRows = z.array(
  z.object({
    direction: z.string(),
    kind: z.string(),
    ref: z.string(),
    version_label: z.string().nullable(),
    version_hash: z.string().nullable(),
    step_kind: z.string(),
    micros: z.string(),
    iso: z.string(),
    seq: z.coerce.number(),
    span_ref: z.string(),
    service: z.string().nullable(),
  }),
);

/** The writes and deletes of the artifacts, by `kind\0ref`, narrowed to the end of `until` (micros) when given. */
async function writesOf(
  tx: Tx,
  chain: LedgerContext,
  artifacts: readonly { kind: string; ref: string }[],
): Promise<Map<string, Write[]>> {
  const out = new Map<string, Write[]>();
  if (artifacts.length === 0) return out;
  const pairs = sql.join(
    artifacts.map((a) => sql`(${a.kind}, ${a.ref})`),
    sql`, `,
  );
  const rows = writeRows.parse(
    await dbOf(tx).execute(sql`
      select r.direction, r.artifact_kind as kind, r.artifact_ref as ref, r.version_label, r.version_hash,
             s.step_kind, (extract(epoch from coalesce(s.ended_at, s.started_at)) * 1000000)::bigint::text as micros,
             ${ISO("coalesce(s.ended_at, s.started_at)")} as iso, s.seq, s.span_ref, s.service_name as service
      from span_artifact_ref r
      join span s on s.id = r.span_id and ${spanChainFilter("s", chain)}
      where ${chainFilter("r", chain)} and (r.artifact_kind, r.artifact_ref) in (${pairs})
        and r.direction in ('input', 'output') and s.step_kind is not null
        and coalesce(s.ended_at, s.started_at) is not null
        and (r.direction = 'input' and s.step_kind = 'delete'
             or r.direction = 'output' and s.step_status is distinct from 'failed')
        and not exists (
          select 1 from span l
          where ${chainFilter("l", chain)} and l.trace_id = s.trace_id and l.span_id = s.span_id and l.seq > s.seq)`),
  );
  for (const r of rows) {
    const key = `${r.kind}\0${r.ref}`;
    const list = out.get(key) ?? [];
    list.push({
      isDelete: r.direction === "input",
      at: BigInt(r.micros),
      iso: r.iso,
      seq: r.seq,
      versionKey: versionKeyOf(r.version_label, r.version_hash),
      stepSpanRef: r.span_ref,
      stepKind: r.step_kind,
      service: r.service ?? "",
    });
    out.set(key, list);
  }
  return out;
}

const byTime = (a: Write, b: Write) => {
  if (a.at !== b.at) return a.at < b.at ? -1 : 1;
  return a.seq - b.seq;
};

/** Both labels or both hashes. */
const comparable = (a: string, b: string) =>
  a !== "" && b !== "" && a.slice(0, 2) === b.slice(0, 2);

/** The verdict of one node over its writes (already cut at the time of the read). */
function verdictOf(node: StateNode, all: readonly Write[]): AtRead {
  const none = (state: AtRead["state"], reason: AtRead["reason"]): AtRead => ({
    state,
    reason,
    newerVersionLabel: null,
    newerAt: null,
    newerStepId: null,
  });
  if (node.versionKey === "" || node.kind === "")
    return none("unknown", "no_version");
  const same = all.filter(
    (w) => !w.isDelete && w.versionKey === node.versionKey,
  );
  // A chunk lives in the index of its writer: the writes of other writers say nothing of it.
  const writers = new Set(same.map((w) => w.service));
  const writes =
    node.kind === "chunk" ? all.filter((w) => writers.has(w.service)) : all;
  const last = same.reduce<bigint | null>(
    (m, w) => (m === null || w.at > m ? w.at : m),
    null,
  );
  if (last === null) return none("unknown", "not_written_before_read");
  const later = [...writes].sort(byTime);
  const del = later.find((w) => w.isDelete && w.at >= last);
  if (del !== undefined)
    return { ...none("stale", "deleted"), newerAt: del.iso };
  const newer = later.find(
    (w) =>
      !w.isDelete &&
      w.versionKey !== node.versionKey &&
      comparable(node.versionKey, w.versionKey) &&
      w.at > last,
  );
  if (newer !== undefined) {
    const step = later.find(
      (w) => !w.isDelete && w.versionKey === newer.versionKey && w.at > last,
    );
    return {
      state: "stale",
      reason: "newer_version",
      newerVersionLabel: newer.versionKey.startsWith("v:")
        ? newer.versionKey.slice(2)
        : null,
      newerAt: newer.iso,
      newerStepId: step === undefined ? null : `step:${step.stepSpanRef}`,
    };
  }
  const unclear = writes.some(
    (w) =>
      !w.isDelete &&
      w.versionKey !== node.versionKey &&
      w.at >= last &&
      (!comparable(node.versionKey, w.versionKey) || w.at === last),
  );
  return unclear
    ? none("unknown", "unclear_later_write")
    : none("current", "latest_at_read");
}

/** The span kinds whose writes make a version live now: the index write, the parse, the data write. */
const STATE_WRITERS: Readonly<Record<string, string>> = {
  chunk: "upsert",
  document: "parse",
  record: "data-write",
};

/**
 * The verdict of each node at the time `until` (`timestamptz` text; null: now, every write counts),
 * by node key. The whole millisecond of `until` counts. At most `MAX_JUDGED` nodes, in the order given.
 * With `liveOnly` only the writes that make a version live count (see `STATE_WRITERS`, and deletes):
 * a version a step merely names as an output is then `unknown`, not `current`.
 */
export async function artifactStatesAt(
  tx: Tx,
  chain: LedgerContext,
  nodes: readonly StateNode[],
  until: string | null,
  liveOnly = false,
): Promise<Map<string, AtRead>> {
  const judged = nodes.slice(0, MAX_JUDGED);
  const out = new Map<string, AtRead>();
  const writes = await writesOf(tx, chain, [
    ...new Map(
      judged.map((n) => [`${n.kind}\0${n.ref}`, { kind: n.kind, ref: n.ref }]),
    ).values(),
  ]);
  let limit: bigint | null = null;
  if (until !== null) {
    const [row] = z
      .array(z.object({ micros: z.string() }))
      .parse(
        await dbOf(tx).execute(
          sql`select (extract(epoch from date_trunc('milliseconds', ${until}::timestamptz)) * 1000000)::bigint::text as micros`,
        ),
      );
    limit = BigInt(row?.micros ?? "0") + 999n;
  }
  for (const n of judged) {
    const named = writes.get(`${n.kind}\0${n.ref}`) ?? [];
    const all = liveOnly
      ? named.filter((w) => w.isDelete || w.stepKind === STATE_WRITERS[n.kind])
      : named;
    out.set(
      n.key,
      verdictOf(n, limit === null ? all : all.filter((w) => w.at <= limit)),
    );
  }
  return out;
}

/**
 * The versions of a chunk or record that are live now: for each writer (`service.name`) the version
 * of its last write, unless that write is a delete. Distinct version keys, `''` left out.
 */
export async function liveVersionsOf(
  tx: Tx,
  chain: LedgerContext,
  kind: string,
  ref: string,
): Promise<string[]> {
  const writes =
    (await writesOf(tx, chain, [{ kind, ref }])).get(`${kind}\0${ref}`) ?? [];
  const last = new Map<string, Write>();
  for (const w of [...writes].sort(byTime)) last.set(w.service, w);
  return [
    ...new Set(
      [...last.values()].flatMap((w) =>
        w.isDelete || w.versionKey === "" ? [] : [w.versionKey],
      ),
    ),
  ].sort();
}
