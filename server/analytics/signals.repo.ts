/**
 * The signals S1-S10 of an environment, computed at read time from `span` and its child tables
 * (nothing is stored per signal). A signal is present when the environment has at least one span of its kind
 * (any time, any agent): each one is a narrowed existence probe (`exists ... limit 1`) on the
 * chain key, never an aggregate over the window. S7, S8 and S11 are not collected by this version.
 *
 * What supports each signal (the rule each one applies to `span`):
 * - S1 turn: an activity span (agent turn, LLM call or tool call; index `span_activity_received_idx`).
 * - S2 identity: a span that names a conversation or an end user (partial indexes
 *   `span_conversation_idx`, `span_end_user_received_idx`).
 * - S3 tools: a tool call: kind `tool`, or kind `retrieval` with a name of its own (`isToolCallSpan`).
 *   A tool name is only ever set together with a tool kind, so kind `tool` covers the null kind.
 * - S4 retrieval with ids: an identified document item (the span declared its id; a score or a
 *   record kind always come with one). `identified` is the rule M3 uses.
 * - S5 item metadata: a document item with declared C1 keys.
 * - S6 content hash: a document item with a content hash.
 * - S9 index writes: a successful `ingest.upsert` / `ingest.delete` span that names chunk ids.
 * - S10 source reads: a successful `ingest.parse` with a source id and a version or hash, a
 *   successful chunk-less `ingest.delete` with a source id, or a successful `data.write` with
 *   record ids.
 * Cost when a signal is ABSENT (no index narrows it, measured on the shared bench, app role):
 * S3 scans `span` (a seq scan of the environment: 140 ms at 1M spans, 490 ms at 5M); S4-S6 scan the environment's
 * `span_document` rows when documents exist but none match (55 ms at 1M, 80-390 ms at 5M); the
 * others are indexed (under 15 ms). A present signal costs about 0.1 ms. Accepted for now.
 * Observer events are not read: the signals are the pipeline's own events.
 */
import { atOrAfterFloor } from "../db/ledger-floor";
import { sql, type SQL } from "drizzle-orm";
import type { SignalId } from "#shared/capabilities";
import type { LedgerContext } from "../ledger";
import { RETRIEVAL_SPAN } from "../semconv/generated";
import { activityPredicate } from "../trace/trace.repo";
import type { Tx, TenantTx } from "../utils/tenant";
import { queryable } from "./slice.repo";

/** Separator of the select list of a probe statement. */
const COMMA = sql`, `;

/** Signals this version computes; S7, S8 and S11 are never recorded. */
const PROBED: readonly SignalId[] = [
  "S1",
  "S2",
  "S3",
  "S4",
  "S5",
  "S6",
  "S9",
  "S10",
];

/** The chain-key filter of `alias`. */
function inChainSql(alias: string, chain: LedgerContext): SQL {
  const a = sql.raw(alias);
  return sql`${a}.tenant_id = ${chain.tenantId} and ${a}.project_id = ${chain.projectId}
    and ${a}.environment_id = ${chain.environmentId}`;
}

/** {@link inChainSql} for a row `alias` of `span`: also received on or after the retention floor. */
function inSpanChainSql(alias: string, chain: LedgerContext): SQL {
  return sql`${inChainSql(alias, chain)} and ${atOrAfterFloor(alias, chain)}`;
}

/**
 * The probes of each signal: a `select s.received_at, s.trace_id, s.started_at from ...` that
 * returns the spans supporting it. A signal holds when any of its probes returns a row. A
 * document probe has two shapes: `present` starts from the documents (the first row ends it) and
 * `timed` starts from the tool spans in receipt order (the order of the activity index), so the
 * newest or oldest one is found with no sort of every document.
 */
interface Probe {
  present: SQL;
  timed: SQL;
}

function probesOf(chain: LedgerContext): Partial<Record<SignalId, Probe[]>> {
  const cols = sql`s.received_at, s.trace_id, s.started_at`;
  const onSpan = (where: SQL): Probe => {
    const probe = sql`select ${cols} from span s where ${inSpanChainSql("s", chain)} and ${where}`;
    return { present: probe, timed: probe };
  };
  const onDocument = (where: SQL): Probe => ({
    // The floor is a lateral lookup of the span: the documents drive the probe, as without a floor.
    present: sql`select ${cols} from span_document d
      cross join lateral (select s.received_at, s.trace_id, s.started_at from span s
        where s.id = d.span_id and ${atOrAfterFloor("s", chain)} limit 1) s
      where ${inChainSql("d", chain)} and ${where}`,
    timed: sql`select ${cols} from span s
      where ${inSpanChainSql("s", chain)} and (s.tool_name is not null or s.tool_kind is not null)
        and exists (select 1 from span_document d where d.span_id = s.id and ${where})`,
  });
  const onStep = (where: SQL): Probe =>
    onSpan(sql`s.status <> 'error' and ${where}`);
  const hasChunk = sql`exists (select 1 from span_chunk c where c.span_id = s.id and c.chunk_id <> '')`;
  return {
    S1: [onSpan(sql`${activityPredicate}`)],
    S2: [
      onSpan(sql`s.conversation_key is not null`),
      onSpan(sql`s.end_user_ref is not null`),
    ],
    S3: [
      onSpan(sql`s.tool_kind = 'tool'`),
      onSpan(
        sql`s.tool_kind = 'retrieval' and s.tool_name <> ${RETRIEVAL_SPAN}`,
      ),
    ],
    S4: [onDocument(sql`d.identified`)],
    S5: [onDocument(sql`d.declared is not null and d.declared <> '{}'::jsonb`)],
    S6: [onDocument(sql`d.content_hash is not null`)],
    S9: [
      onStep(sql`s.step_kind = 'upsert' and ${hasChunk}`),
      onStep(sql`s.step_kind = 'delete' and ${hasChunk}`),
    ],
    S10: [
      onStep(
        sql`s.step_kind = 'parse' and s.step_source_id <> ''
          and (s.step_version_label <> '' or s.step_version_hash <> '')`,
      ),
      onStep(
        sql`s.step_kind = 'delete' and s.step_source_id <> ''
          and not exists (select 1 from span_chunk c where c.span_id = s.id)`,
      ),
      onStep(
        sql`s.step_kind = 'data-write' and exists (
          select 1 from span_artifact_ref r where r.span_id = s.id
            and r.artifact_kind = 'record' and r.direction = 'output')`,
      ),
    ],
  };
}

/** Which probes of each signal hold: one flag per probe, in the order of {@link probesOf}. */
export type SignalArms = ReadonlyMap<SignalId, readonly boolean[]>;

/** The probes of S1-S10 that hold: one statement, one `exists` per probe. */
export async function probeArms(
  tx: Tx | TenantTx,
  chain: LedgerContext,
): Promise<SignalArms> {
  const probes = probesOf(chain);
  const columns = PROBED.flatMap((signal) =>
    (probes[signal] ?? []).map((p, i) => {
      const alias = sql.raw(`"${signal}_${i}"`);
      return sql`exists (${p.present} limit 1) as ${alias}`;
    }),
  );
  const [row] = await queryable(tx).execute<Record<string, boolean>>(
    sql`select ${sql.join(columns, COMMA)}`,
  );
  return new Map(
    PROBED.map((signal) => [
      signal,
      (probes[signal] ?? []).map((_, i) => row?.[`${signal}_${i}`] === true),
    ]),
  );
}

/** The signals of S1-S10 present: those with at least one probe that holds. */
export const signalsOf = (arms: SignalArms): SignalId[] =>
  PROBED.filter((s) => arms.get(s)?.some(Boolean) === true);

/** First and last time (event time of the turn) a present signal was seen. */
export interface SignalSeenAt {
  signal: SignalId;
  firstSeen: Date | null;
  lastSeen: Date | null;
}

/**
 * First and last time of each present signal (`arms`, from {@link probeArms}): the oldest and newest span (by receipt, the
 * order of the indexes) that supports it, one `limit 1` probe per probe and direction. The time
 * is the start of the earliest agent span of that span's trace (the turn), else the span's own
 * start. The receipt order stands for the event order: out-of-order arrival can shift it.
 */
export async function signalTimes(
  tx: Tx | TenantTx,
  chain: LedgerContext,
  arms: SignalArms,
): Promise<SignalSeenAt[]> {
  const probes = probesOf(chain);
  const wanted = signalsOf(arms);
  if (wanted.length === 0) return [];
  const edge = (signal: SignalId, dir: "asc" | "desc"): SQL => {
    const order = sql.raw(dir);
    // A probe known absent is not read again (an absent probe can cost a scan).
    const parts = (probes[signal] ?? [])
      .filter((_, i) => arms.get(signal)?.[i] === true)
      .map(
        (p) =>
          sql`(select * from (${p.timed}) q order by q.received_at ${order}, q.started_at ${order} limit 1)`,
      );
    return sql`(select coalesce(
        (select min(a.started_at) from span a where ${inSpanChainSql("a", chain)}
          and a.trace_id = p.trace_id and a.turn_kind = 'agent'), p.started_at)
      from (${sql.join(parts, sql` union all `)}) p
      order by p.received_at ${order}, p.started_at ${order} limit 1)`;
  };
  const columns = wanted.flatMap((signal) => {
    const first = sql.raw(`"${signal}_first"`);
    const last = sql.raw(`"${signal}_last"`);
    return [
      sql`${edge(signal, "asc")} as ${first}`,
      sql`${edge(signal, "desc")} as ${last}`,
    ];
  });
  const [row] = await queryable(tx).execute<
    Record<string, string | Date | null>
  >(sql`select ${sql.join(columns, COMMA)}`);
  const at = (v: string | Date | null | undefined): Date | null =>
    v === null || v === undefined ? null : new Date(v);
  return wanted.map((signal) => ({
    signal,
    firstSeen: at(row?.[`${signal}_first`]),
    lastSeen: at(row?.[`${signal}_last`]),
  }));
}
