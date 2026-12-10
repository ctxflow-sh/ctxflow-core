/**
 * Never retrieved (M13 T3): the live chunks of the index that no agent retrieved in a range, by
 * document or by chunk. Read at query time from the chunk events (`chunkEvents`, with the
 * live stretches of a chunk worked out by window functions) and the retrieved items
 * (`span_document` of the tool spans of the range): no table and no cache. Ids, versions and counts only, never content. Pure function of the database: the
 * caller opens the tenant transaction (`withTenant`, with the project).
 */
import { sql, type SQL } from "drizzle-orm";
import type { SignalId } from "#shared/capabilities";
import {
  S4_UNLOCK,
  appliedRange,
  available,
  partial,
  unavailable,
  type Figure,
  type MatchGuard,
  type NeverChunkRow,
  type NeverDocumentRow,
  type NeverRetrieved,
  type NeverRetrievedContent,
  type NeverRetrievedItems,
  type NeverRetrievedQuery,
  type Ratio,
} from "#shared/data-views";
import { signalGuidePath } from "#shared/docs";
import {
  missingSignalsReason,
  missingSignalsUnlockedBy,
} from "#shared/metrics";
import type { LedgerContext } from "../ledger";
import { decodeJsonCursor, validCursorTime } from "../utils/page";
import type { TenantTx } from "../utils/tenant";
import { sourceTitles } from "./display-facts";
import { chunkEvents, pipelineWins } from "./index-events";
import { spanWindowFilters } from "./slice";
import { withoutJit } from "./lineage";
import { presentSignals } from "./metrics";

/** Signals the view needs: S4 (what was retrieved, by id) and S9 (what the index holds). */
const NEEDS: readonly SignalId[] = ["S4", "S9"];

function ratio(numerator: number, denominator: number): Ratio {
  return { numerator, denominator, ratio: numerator / denominator };
}

/** `ratio` for a count over a denominator that may be 0: null then, never a fake 0 or 100 %. */
function ratioOrNull(numerator: number, denominator: number): Ratio | null {
  return denominator === 0 ? null : ratio(numerator, denominator);
}

/** Retrieval calls the S4 coverage looks at: the newest ones, so the read never scans the environment. */
const S4_COVERAGE_CALLS = 1000;

/**
 * Coverage of S4 over the newest {@link S4_COVERAGE_CALLS} retrieval or rerank calls of the
 * environment (a client and server pair once): calls with an identified item,
 * over calls. Narrowed to the newest spans of those kinds, then counted.
 */
async function readS4Coverage(
  tx: TenantTx,
  chain: LedgerContext,
): Promise<Ratio | null> {
  const [row] = await tx.execute<{ num: string; den: string }>(sql`
    with recent as (
      select s.id, coalesce(s.pair_id, s.trace_id || '/' || s.span_id) as call_key
      from span s
      where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
        and s.environment_id = ${chain.environmentId} and s.tool_kind in ('retrieval', 'rerank')
      order by s.received_at desc limit ${S4_COVERAGE_CALLS}),
    calls as (
      select r.call_key, bool_or(exists (
        select 1 from span_document d where d.span_id = r.id
          and d.identified)) as identified
      from recent r group by r.call_key)
    select (count(*) filter (where identified))::text as num, count(*)::text as den from calls`);
  return row === undefined
    ? null
    : ratioOrNull(Number(row.num), Number(row.den));
}

const iso = (value: string | Date): string => new Date(value).toISOString();

/** Keyset position of the last row of a page: [never chunks, key] for documents, [since, key] for chunks. */
const encodeCursor = (parts: (string | number)[]): string =>
  Buffer.from(JSON.stringify(parts)).toString("base64url");

const invalidCursor = () =>
  createError({ statusCode: 400, statusMessage: "Invalid cursor" });

const isKey = (v: unknown): v is string =>
  typeof v === "string" && /^[0-9a-f]{32}$/.test(v);

/** Totals and guard counts repeated on every row, so an empty page still carries them. */
type Totals = {
  total: number;
  never_total: number;
  /** Distinct chunk ids retrieved in the range, and how many of them are chunk ids of the index. */
  retrieved: number;
  matched: number;
};

/** A row of the page; the left join gives one row of nulls for an empty page. */
const isRow = <T extends { key: string | null }>(
  r: T,
): r is T & { key: string } => r.key !== null;

/**
 * CTEs shared by both levels, each evaluated once: `live` (live chunks of the range, each with
 * `retrieved`: its chunk id was retrieved, and `doc_retrieved`: a retrieved item declares its
 * `source_id`) and `guard` (retrieved ids and how many are chunk ids of the index).
 *
 * `live0` is the live stretches of the chunk events up to `to`: an event starts a stretch when it
 * is not a delete and the event before it is (or there is none); a stretch counts when it crosses
 * the range and is not empty. `seen0` is the chunk items the tool spans of the range returned.
 * An item read by its text hash (the id did not match) is not resolved to a chunk.
 */
function liveCtes(
  chain: LedgerContext,
  query: NeverRetrievedQuery,
  pipeline: boolean,
): SQL {
  const from = query.from ?? null;
  const to = query.to ?? null;
  const window = sql.join(spanWindowFilters(chain, query), sql` and `);
  return sql`
    ev as materialized (${chunkEvents(chain, { upTo: to })}),
    ev0 as (
      select e.index_name, e.chunk_id, e.observed_at as valid_from, e.seq, e.pos,
             e.source_id, e.source_version,
             case when e.op <> 'delete' and coalesce(lag(e.op = 'delete') over w, true)
                  then e.observed_at end as stretch_mark,
             (e.op <> 'delete'
              and (lead(e.observed_at) over w is null or lead(e.observed_at) over w > e.observed_at)
              and (${to}::timestamptz is null or e.observed_at < ${to}::timestamptz)
              and (${from}::timestamptz is null or lead(e.observed_at) over w is null
                   or lead(e.observed_at) over w > ${from}::timestamptz)) as q
      from ev e
      window w as (partition by e.index_name, e.chunk_id order by e.observed_at, e.seq, e.pos)),
    ev1 as (
      select ev0.*, max(ev0.stretch_mark) over w as stretch_start,
             coalesce(bool_or(ev0.q) over (w rows between 1 following and unbounded following), false) as later_q
      from ev0
      window w as (partition by ev0.index_name, ev0.chunk_id order by ev0.valid_from, ev0.seq, ev0.pos)),
    live0 as materialized (
      select index_name, chunk_id, source_id, source_version, stretch_start as in_index_since
      from ev1 where q and not later_q),
    seen0 as materialized (
      select distinct d.item_ref, nullif(d.declared ->> 'ctxflow.source_id', '') as source_id
      from span
      join span_document d on d.span_id = span.id
      where ${window} and (span.tool_name is not null or span.tool_kind is not null)
        and d.kind = 'chunk'),
    seen as materialized (select distinct item_ref from seen0),
    -- A document is retrieved when a retrieved item declares it, or, for chunks the pipeline wrote,
    -- when a retrieved chunk of it carries that source (the read side has ids, not C1).
    seen_src as materialized (
      select source_id from seen0 where source_id is not null
      union
      select l.source_id from live0 l
      where ${pipeline}::boolean and l.source_id is not null
        and l.chunk_id in (select item_ref from seen)),
    idx as materialized (select distinct chunk_id from ev),
    live as (
      select l.*,
        (l.chunk_id in (select item_ref from seen)) as retrieved,
        (l.source_id is not null
          and l.source_id in (select source_id from seen_src)) as doc_retrieved
      from live0 l),
    guard as (
      select count(*)::int as retrieved, (count(i.chunk_id))::int as matched
      from seen left join idx i on i.chunk_id = seen.item_ref)`;
}

type DocumentSql = Totals & {
  index_count: number;
  source_id: string | null;
  live_chunks: number;
  never: number;
  since: string;
  key: string | null;
};

/** A page of the list, the totals of the whole range and the guard counts, from one evaluation. */
interface PageRead {
  page: NeverRetrievedItems;
  total: number;
  never: number;
  retrieved: number;
  matched: number;
}

/**
 * Documents (`source_id`, over all indexes) with live chunks nobody retrieved, most such chunks first. A
 * document that a retrieved item declares by `source_id` is retrieved: it is not listed and its
 * chunks count as retrieved at this level.
 */
async function readDocuments(
  tx: TenantTx,
  chain: LedgerContext,
  query: NeverRetrievedQuery,
  pipeline: boolean,
): Promise<PageRead> {
  let after = sql``;
  if (query.cursor !== undefined) {
    const [never, key] = decodeJsonCursor(query.cursor);
    if (
      typeof never !== "number" ||
      !Number.isSafeInteger(never) ||
      !isKey(key)
    ) {
      throw invalidCursor();
    }
    after = sql`where (g.never < ${never} or (g.never = ${never} and g.key > ${key}))`;
  }
  const rows = await tx.execute<DocumentSql>(sql`
    with ${liveCtes(chain, query, pipeline)},
    tot as (
      select count(*)::int as total,
        (count(*) filter (where not retrieved and not doc_retrieved))::int as never_total
      from live),
    g as (
      select l.source_id, count(distinct l.index_name)::int as index_count, count(*)::int as live_chunks,
        (count(*) filter (where not l.retrieved and not l.doc_retrieved))::int as never,
        to_char(min(l.in_index_since) at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') as since,
        md5(jsonb_build_array(l.source_id)::text) as key
      from live l group by l.source_id
      having count(*) filter (where not l.retrieved and not l.doc_retrieved) > 0)
    select tot.total, tot.never_total, guard.retrieved, guard.matched, p.*
    from tot cross join guard left join (
      select * from g ${after} order by g.never desc, g.key limit ${query.limit + 1}) p on true
    order by p.never desc nulls last, p.key`);
  const found = rows.filter(isRow);
  const page = found.slice(0, query.limit);
  const last = page.at(-1);
  const titleOf = await titlesOf(tx, chain, page);
  const items: NeverDocumentRow[] = page.map((r) => ({
    sourceId: r.source_id,
    sourceTitle: titleOf(r.source_id),
    indexCount: r.index_count,
    liveChunks: r.live_chunks,
    neverRetrievedChunks: r.never,
    fullyNeverRetrieved: r.never === r.live_chunks,
    inIndexSince: iso(r.since),
  }));
  return {
    ...totalsOf(rows),
    page: {
      level: "documents",
      items,
      nextCursor:
        found.length > query.limit && last !== undefined
          ? encodeCursor([last.never, last.key])
          : null,
    },
  };
}

/** Totals and guard counts of the first row (they are the same on all). */
function totalsOf(rows: readonly Totals[]) {
  const [first] = rows;
  return {
    total: first?.total ?? 0,
    never: first?.never_total ?? 0,
    retrieved: first?.retrieved ?? 0,
    matched: first?.matched ?? 0,
  };
}

type ChunkSql = Totals & {
  index_name: string;
  chunk_id: string;
  source_id: string | null;
  source_version: string | null;
  since: string;
  since_text: string;
  key: string | null;
};

/** The declared title of a `source_id` (null for none or for no source), for the rows of one page. */
async function titlesOf(
  tx: TenantTx,
  chain: LedgerContext,
  rows: readonly { source_id: string | null }[],
): Promise<(id: string | null) => string | null> {
  const titles = await sourceTitles(
    tx,
    chain,
    rows.flatMap((r) => (r.source_id === null ? [] : [r.source_id])),
  );
  return (id) => (id === null ? null : (titles.get(id) ?? null));
}

/** Live chunks nobody retrieved, in the index the longest first. */
async function readChunks(
  tx: TenantTx,
  chain: LedgerContext,
  query: NeverRetrievedQuery,
  pipeline: boolean,
): Promise<PageRead> {
  let after = sql``;
  if (query.cursor !== undefined) {
    const [since, key] = decodeJsonCursor(query.cursor);
    if (typeof since !== "string" || !validCursorTime(since) || !isKey(key)) {
      throw invalidCursor();
    }
    after = sql`and (c.in_index_since > ${since}::timestamptz
      or (c.in_index_since = ${since}::timestamptz and c.key > ${key}))`;
  }
  const rows = await tx.execute<ChunkSql>(sql`
    with ${liveCtes(chain, query, pipeline)},
    tot as (
      select count(*)::int as total, (count(*) filter (where not retrieved))::int as never_total
      from live),
    c as (
      select l.index_name, l.chunk_id, l.source_id, l.source_version, l.in_index_since,
        md5(jsonb_build_array(l.index_name, l.chunk_id)::text) as key
      from live l where not l.retrieved)
    select tot.total, tot.never_total, guard.retrieved, guard.matched, p.*
    from tot cross join guard left join (
      select c.index_name, c.chunk_id, c.source_id, c.source_version, c.in_index_since,
        to_char(c.in_index_since at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"') as since,
        c.in_index_since::text as since_text, c.key
      from c where true ${after}
      order by c.in_index_since, c.key limit ${query.limit + 1}) p on true
    order by p.in_index_since, p.key`);
  const found = rows.filter(isRow);
  const page = found.slice(0, query.limit);
  const last = page.at(-1);
  const chunkTitle = await titlesOf(tx, chain, page);
  const items: NeverChunkRow[] = page.map((r) => ({
    chunkId: r.chunk_id,
    indexName: r.index_name,
    sourceId: r.source_id,
    sourceTitle: chunkTitle(r.source_id),
    version: r.source_version,
    inIndexSince: iso(r.since),
  }));
  return {
    ...totalsOf(rows),
    page: {
      level: "chunks",
      items,
      nextCursor:
        found.length > query.limit && last !== undefined
          ? encodeCursor([last.since_text, last.key])
          : null,
    },
  };
}

const NO_LIVE_CHUNKS = "No live chunks in the index for this range.";
const ZERO_MATCH =
  "Retrieved ids do not match the index chunk ids: the retriever does not return the chunk_id. Every chunk would look never retrieved.";
const ZERO_MATCH_UNLOCK =
  "Retriever spans whose document.id is the index chunk_id (ctxflow-otel retriever spans)";
const PARTIAL_REASON =
  "Some retrieved ids are not chunk ids of the index, or some retrievals carry no ids: chunks that were retrieved may be listed here.";

/**
 * The figure of the view. `unavailable` (figures null, never 0) without S4 or S9, with no live
 * chunk in the range, or when retrievals exist and none matches an index chunk id; `partial`
 * when either the match rate or the S4 coverage is below 100 %.
 */
export async function readNeverRetrieved(
  tx: TenantTx,
  chain: LedgerContext,
  query: NeverRetrievedQuery,
): Promise<NeverRetrieved> {
  const base = {
    environmentId: chain.environmentId,
    range: appliedRange(query.from ?? null, query.to ?? null),
  };
  const present = await presentSignals(tx, chain);
  const missing = NEEDS.filter((s) => !present.has(s));
  const [first] = missing;
  if (first !== undefined) {
    return {
      ...base,
      result: unavailable<NeverRetrievedContent>(
        missingSignalsReason(missing),
        missingSignalsUnlockedBy(missing),
        missing.map(signalGuidePath).find((p) => p !== null) ?? null,
      ),
    };
  }
  await withoutJit(tx);
  const pipeline = await pipelineWins(tx, chain);
  // The history is sorted once per request: keep it in memory (transaction-local).
  await tx.execute(sql`select set_config('work_mem', '64MB', true)`);
  const read =
    query.level === "documents"
      ? await readDocuments(tx, chain, query, pipeline)
      : await readChunks(tx, chain, query, pipeline);
  if (read.total === 0) {
    return {
      ...base,
      result: unavailable<NeverRetrievedContent>(NO_LIVE_CHUNKS, null),
    };
  }
  const { retrieved, matched } = read;
  if (retrieved > 0 && matched === 0) {
    return {
      ...base,
      result: unavailable<NeverRetrievedContent>(
        ZERO_MATCH,
        ZERO_MATCH_UNLOCK,
        signalGuidePath("S4"),
      ),
    };
  }
  const matchRate = ratioOrNull(matched, retrieved);
  const s4Coverage = await readS4Coverage(tx, chain);
  const full = (r: Ratio | null): boolean =>
    r === null || r.numerator === r.denominator;
  const guard: MatchGuard = {
    matchRate,
    s4Coverage,
    complete: full(matchRate) && full(s4Coverage),
  };
  const content: NeverRetrievedContent = {
    guard,
    total: ratio(read.never, read.total),
    page: read.page,
  };
  const result: Figure<NeverRetrievedContent> = guard.complete
    ? available(content)
    : partial(content, PARTIAL_REASON, S4_UNLOCK, signalGuidePath("S4"));
  return { ...base, result };
}
