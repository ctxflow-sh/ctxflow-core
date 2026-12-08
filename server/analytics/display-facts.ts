/**
 * Raw facts the visible names are composed from (`displayName`, 5.1 spec section 7): what a
 * conversation was about, the number of a chunk in its document and the number of a version in its
 * source. Computed at read time from `span` and its child tables, one statement per page, scoped
 * to the page's conversations or sources, and only from event times with a tie-break on the value.
 * Nothing is stored. Pure functions of the database: the caller opens the tenant transaction.
 *
 * A document is reached through the spans that name it (`span_artifact_ref`, kind `document`): the
 * parse, chunk and upsert spans of its ingestion. Their chunk ids (`span_chunk`) lead to the items
 * a retrieval returned (`span_document`, by `item_ref`). A document that no ingestion span names
 * has no title, no version series and no chunk numbers here: there is no index that finds it by the
 * `source_id` a retrieved item declares (a jsonb key cannot use an index under row security).
 */
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import { TOPICS_SHOWN, type ConversationTopics } from "#shared/agent-read";
import type { VersionFacts } from "#shared/lineage";
import { NO_VERSION } from "#shared/version-key";
import type { LedgerContext } from "../ledger";
import type { TenantTx } from "../utils/tenant";
import { chainFilter, latestSpan } from "./index-events";

/** `(a, b, c)` of bound values, for an `in` list. */
export function inList(values: readonly (string | number)[]): SQL {
  return sql`(${sql.join(
    values.map((v) => sql`${v}`),
    sql`, `,
  )})`;
}

const topicRow = z.object({
  kind: z.enum(["document", "tool"]),
  conversation_key: z.string(),
  name: z.string(),
  total: z.number().int(),
});

/**
 * What each conversation of `keys` (conversation keys) was about, by key: the documents it
 * retrieved (chunks only, never records; traces that retrieved them desc, first retrieval,
 * `source_id`) and the non-retrieval tools it called (logical calls desc, name). A conversation is
 * the traces that hold a span marked with its key (`span_conversation_idx`); a turn is a trace.
 * One aggregate statement for the whole page.
 */
export async function conversationTopics(
  tx: TenantTx,
  chain: LedgerContext,
  keys: readonly string[],
): Promise<Map<string, ConversationTopics>> {
  const result = new Map<string, ConversationTopics>(
    keys.map((key) => [
      key,
      { documents: [], documentCount: 0, tools: [], toolCount: 0 },
    ]),
  );
  if (keys.length === 0) return result;
  const rows = await tx.execute(sql`
    with tr as (
      select distinct s.conversation_key, s.trace_id
      from span s
      where ${chainFilter("s", chain)} and s.conversation_key in ${inList(keys)}),
    act as (
      select tr.conversation_key, a.id, a.trace_id, a.tool_name, a.tool_kind, a.pair_id, a.started_at
      from tr join span a on ${chainFilter("a", chain)} and a.trace_id = tr.trace_id
        and (a.tool_name is not null or a.tool_kind is not null)
        and ${latestSpan("a", chain)}),
    docs as (
      select act.conversation_key,
        nullif(d.declared ->> 'ctxflow.source_id', '') as name,
        count(distinct act.trace_id) as turns, min(act.started_at) as first_at
      from act join span_document d on d.span_id = act.id and ${chainFilter("d", chain)}
      where d.kind = 'chunk' and nullif(d.declared ->> 'ctxflow.source_id', '') is not null
      group by 1, 2),
    ranked_docs as (
      select conversation_key, name,
        row_number() over (partition by conversation_key
          order by turns desc, first_at nulls last, name) as rn,
        count(*) over (partition by conversation_key)::int as total
      from docs),
    calls as (
      select conversation_key,
        min(tool_name) filter (where coalesce(tool_kind, 'tool') = 'tool') as name
      from act
      group by conversation_key, trace_id,
        case when pair_id is null then 'call:' || id::text else 'pair:' || pair_id end
      -- A logical call with a retrieval row (a named retrieval tool, or the client side of one) is no topic tool.
      having bool_or(coalesce(tool_kind, 'tool') = 'tool') and not bool_or(tool_kind = 'retrieval')),
    tools as (
      select conversation_key, name, count(*) as n from calls group by 1, 2),
    ranked_tools as (
      select conversation_key, name,
        row_number() over (partition by conversation_key order by n desc, name) as rn,
        count(*) over (partition by conversation_key)::int as total
      from tools)
    select 'document' as kind, conversation_key, name, total, rn from ranked_docs
      where rn <= ${TOPICS_SHOWN}
    union all
    select 'tool', conversation_key, name, total, rn from ranked_tools
      where rn <= ${TOPICS_SHOWN}
    order by 1, 2, 5`);
  for (const row of rows.map((r) => topicRow.parse(r))) {
    const topics = result.get(row.conversation_key);
    if (topics === undefined) continue;
    if (row.kind === "document") {
      topics.documents.push(row.name);
      topics.documentCount = row.total;
    } else {
      topics.tools.push(row.name);
      topics.toolCount = row.total;
    }
  }
  return result;
}

/** Key of a chunk in the maps of `chunkOrdinals`: its document (`''` when none) and its `item_ref`. */
export function chunkKey(sourceId: string | null, itemRef: string): string {
  return JSON.stringify([sourceId ?? "", itemRef]);
}

const ordinalRow = z.object({
  source_id: z.string(),
  item_ref: z.string(),
  ordinal: z.number().int(),
});

/** A chunk to number: its C1 `source_id` (null: no document declared) and `item_ref`. */
export interface ChunkRef {
  sourceId: string | null;
  itemRef: string;
}

/**
 * Number of each chunk of `refs` in its document, by `chunkKey`: the 1-based position of its
 * `item_ref` among the distinct retrieved `item_ref`s of the document in the environment, by first
 * retrieval (span start) then `item_ref`. The chunks of a document are those its ingestion spans
 * name (`span_artifact_ref` document, `span_chunk`). Items with no id of their own are not chunks
 * of the catalog (`identified`) and get no number; a record is no chunk and is never numbered.
 */
export async function chunkOrdinals(
  tx: TenantTx,
  chain: LedgerContext,
  refs: readonly ChunkRef[],
): Promise<Map<string, number>> {
  const result = new Map<string, number>();
  const sources = [
    ...new Set(refs.flatMap((r) => (r.sourceId === null ? [] : [r.sourceId]))),
  ];
  if (sources.length === 0) return result;
  const itemRefs = [...new Set(refs.map((r) => r.itemRef))];
  const rows = await tx.execute(sql`
    select source_id, item_ref, ordinal from (
      select source_id, item_ref,
        (row_number() over (partition by source_id order by first_at nulls last, item_ref))::int as ordinal
      from (
        select k.source_id, k.chunk_id as item_ref, min(sp.started_at) as first_at
        from (
          select distinct r.artifact_ref as source_id, c.chunk_id
          from span_artifact_ref r join span_chunk c on c.span_id = r.span_id
          where ${chainFilter("r", chain)} and r.artifact_kind = 'document'
            and r.artifact_ref in ${inList(sources)}) k
        join span_document d on d.item_ref = k.chunk_id and ${chainFilter("d", chain)}
          and d.identified and d.kind = 'chunk'
        join span sp on sp.id = d.span_id and ${latestSpan("sp", chain)}
        group by 1, 2) g) w
    where item_ref in ${inList(itemRefs)}`);
  for (const row of rows.map((r) => ordinalRow.parse(r))) {
    result.set(chunkKey(row.source_id, row.item_ref), row.ordinal);
  }
  return result;
}

/** What a source id names: an original or a row. */
export type SourceEventKind = "document" | "record";

/** Where to look for the versions of a source: the project and one environment. */
export interface VersionScope {
  tenantId: string;
  projectId: string;
  /** Null when the caller has no environment: there is no series, so no numbers (raw values). */
  environmentId: string | null;
}

/**
 * The version series of one source in an environment: facts by key. The key is a version the
 * ingestion read, or the hash of a version it read (a hash points at the facts of the version it
 * belongs to; a hash-only version is keyed by its hash).
 */
export type SourceVersions = ReadonlyMap<string, VersionFacts>;

const versionRow = z.object({
  source_key: z.string(),
  val: z.string(),
  by_version: z.boolean(),
  ordinal: z.number().int(),
  first_at: z.coerce.date().nullable(),
  hashes: z.array(z.string()),
});

const titleRow = z.object({ source_key: z.string(), title: z.string() });

/**
 * The declared title of each source of `sourceIds` (C1 `source_id`s), by source id: the last
 * `ctxflow.source_title` a retrieval of one of its chunks declared (the chunks its ingestion spans
 * name), in one environment. Without an environment, or for a source no ingestion span names,
 * there is no entry. One statement scoped to those sources; never a computed name.
 */
export async function sourceTitles(
  tx: TenantTx,
  scope: VersionScope,
  sourceIds: readonly string[],
): Promise<Map<string, string>> {
  const result = new Map<string, string>();
  const ids = [...new Set(sourceIds)];
  if (ids.length === 0 || scope.environmentId === null) return result;
  const chain: LedgerContext = {
    tenantId: scope.tenantId,
    projectId: scope.projectId,
    environmentId: scope.environmentId,
  };
  const rows = await tx.execute(sql`
    select distinct on (k.source_id) k.source_id as source_key, t.title
    from (
      select distinct r.artifact_ref as source_id, c.chunk_id
      from span_artifact_ref r join span_chunk c on c.span_id = r.span_id
      where ${chainFilter("r", chain)} and r.artifact_kind = 'document'
        and r.artifact_ref in ${inList(ids)}) k
    cross join lateral (
      select d.declared ->> 'ctxflow.source_title' as title, sp.started_at
      from span_document d join span sp on sp.id = d.span_id
      where ${chainFilter("d", chain)} and d.item_ref = k.chunk_id
        and nullif(d.declared ->> 'ctxflow.source_title', '') is not null
        and nullif(d.declared ->> 'ctxflow.source_id', '') = k.source_id
      order by sp.started_at desc nulls last, d.item_ref desc limit 1) t
    order by k.source_id, t.started_at desc nulls last, k.chunk_id desc`);
  for (const row of rows.map((r) => titleRow.parse(r))) {
    result.set(row.source_key, row.title);
  }
  return result;
}

/** SQL of `versionKey` (`shared/version-key.ts`) for a version and a hash column. */
function versionKeySql(version: SQL, hash: SQL): SQL {
  return sql`coalesce(nullif(nullif(${version}, ''), ${NO_VERSION}), nullif(${hash}, ''))`;
}

/**
 * Version series of the sources `sourceIds` (C1 `source_id`s), by source id, in one environment
 * (5.1 spec, D10). The series is the versions the ingestion read: the spans that name the source
 * (`span_artifact_ref`, of the kind the ids stand for) with the version and hash they declare,
 * keyed by `version`, else by `source_hash`, ordered by first event time then by value. A
 * retrieval adds no value (no index finds a retrieved item by its declared `source_id`). One window
 * statement scoped to those sources. A source never named has no entry; with no environment the
 * result is empty.
 *
 * `kind` is the kind of the items the ids stand for (D21): a `record` series reads the versions
 * of the records a write named, a `document` series the documents, so the same id as a document
 * and as a record never mixes.
 */
export async function sourceVersions(
  tx: TenantTx,
  scope: VersionScope,
  sourceIds: readonly string[],
  kind: SourceEventKind,
): Promise<Map<string, SourceVersions>> {
  const result = new Map<string, SourceVersions>();
  const ids = [...new Set(sourceIds)];
  if (ids.length === 0 || scope.environmentId === null) return result;
  const chain: LedgerContext = {
    tenantId: scope.tenantId,
    projectId: scope.projectId,
    environmentId: scope.environmentId,
  };
  const rows = await tx.execute(sql`
    with seen as (
      select r.artifact_ref as source_key,
        nullif(nullif(coalesce(nullif(r.version_label, ''), sp.step_version_label), ''), ${NO_VERSION}) as version,
        nullif(coalesce(nullif(r.version_hash, ''), sp.step_version_hash), '') as hash,
        coalesce(sp.ended_at, sp.started_at, sp.received_at) as at
      from span_artifact_ref r join span sp on sp.id = r.span_id
      where ${chainFilter("r", chain)} and r.artifact_kind = ${kind}
        and r.artifact_ref in ${inList(ids)} and sp.status <> 'error'
        and ${latestSpan("sp", chain)}),
    -- A hash-only event takes the version its hash belongs to in the same source; a hash under two
    -- versions belongs to the earliest.
    owner as (
      select distinct on (source_key, hash) source_key, hash, version
      from seen where version is not null and hash is not null
      order by source_key, hash, at nulls last, version),
    keyed as (
      select s.source_key, s.hash, s.at,
        coalesce(s.version, o.version) as version,
        ${versionKeySql(sql`coalesce(s.version, o.version)`, sql`s.hash`)} as val
      from seen s
      left join owner o on s.version is null and o.source_key = s.source_key and o.hash = s.hash),
    firsts as (
      select source_key, val, min(at) as first_at, bool_or(version is not null) as by_version,
        coalesce(array_agg(distinct hash) filter (where version is not null and hash is not null), '{}') as hashes
      from keyed
      where val is not null
      group by 1, 2)
    select source_key, val, by_version, first_at, hashes,
      (row_number() over (partition by source_key order by first_at nulls last, val))::int as ordinal
    from firsts
    order by source_key, ordinal`);
  const facts = new Map<string, Map<string, VersionFacts>>();
  const aliases = new Map<string, [string, VersionFacts][]>();
  for (const row of rows.map((r) => versionRow.parse(r))) {
    const fact: VersionFacts = {
      value: row.by_version ? row.val : null,
      versionOrdinal: row.ordinal,
      firstSeenAt: row.first_at?.toISOString() ?? null,
    };
    const forSource =
      facts.get(row.source_key) ?? new Map<string, VersionFacts>();
    forSource.set(row.val, fact);
    facts.set(row.source_key, forSource);
    aliases.set(row.source_key, [
      ...(aliases.get(row.source_key) ?? []),
      ...row.hashes.map((h): [string, VersionFacts] => [h, fact]),
    ]);
  }
  for (const [id, map] of facts) {
    // A hash of a version points at that version (the earliest one when it is under two), unless it is itself the key of another one.
    for (const [hash, fact] of aliases.get(id) ?? []) {
      if (!map.has(hash)) map.set(hash, fact);
    }
    result.set(id, map);
  }
  return result;
}

/** Facts of the version `key` (a declared version or a hash) in a series; null when not in it. */
export function versionFactsOf(
  source: SourceVersions | undefined,
  key: string | null,
): VersionFacts | null {
  if (source === undefined || key === null) return null;
  return source.get(key) ?? null;
}
