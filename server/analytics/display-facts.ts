/**
 * Raw facts the visible names are composed from (`displayName`, 5.1 spec section 7): what a
 * conversation was about, the number of a chunk in its document and the number of a version in its
 * source. Computed at read time, one statement per page, scoped to the page's conversations or
 * sources, and only from event times (`tool_call.started_at`, `turn.started_at`,
 * `source_event.observed_at`) with a tie-break on the value: never `id` or `created_at`, which a
 * replay of the adapters rewrites. Nothing is stored. Pure functions of the database: the caller
 * opens the tenant transaction.
 */
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import { TOPICS_SHOWN, type ConversationTopics } from "#shared/agent-read";
import type { VersionFacts } from "#shared/lineage";
import { NO_VERSION } from "#shared/version-key";
import { contextItem, sourceEvent, toolCall, turn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { boundKey } from "../normalize/keys";
import { liveEnvironmentIds } from "../utils/live-environment";
import type { TenantTx } from "../utils/tenant";
import { logicalCallKey } from "./slice";

/** `(a, b, c)` of bound values, for an `in` list. */
export function inList(values: readonly (string | number)[]): SQL {
  return sql`(${sql.join(
    values.map((v) => sql`${v}`),
    sql`, `,
  )})`;
}

const topicRow = z.object({
  kind: z.enum(["document", "tool"]),
  conversation_id: z.coerce.number().int(),
  name: z.string(),
  total: z.number().int(),
});

/**
 * What each conversation of `ids` was about, by conversation id: the documents it retrieved
 * (chunks only, never records; turns that retrieved them desc, first retrieval, `source_id`) and the non-retrieval tools it
 * called (logical calls desc, name). One aggregate statement for the whole page.
 */
export async function conversationTopics(
  tx: TenantTx,
  chain: LedgerContext,
  ids: readonly number[],
): Promise<Map<number, ConversationTopics>> {
  const result = new Map<number, ConversationTopics>(
    ids.map((id) => [
      id,
      { documents: [], documentCount: 0, tools: [], toolCount: 0 },
    ]),
  );
  if (ids.length === 0) return result;
  const inScope = sql`${turn.tenantId} = ${chain.tenantId}
    and ${turn.projectId} = ${chain.projectId}
    and ${turn.environmentId} = ${chain.environmentId}
    and ${turn.conversationId} in ${inList(ids)}`;
  const sourceId = sql`nullif(${contextItem.declaredC1} ->> 'ctxflow.source_id', '')`;
  // A row of kind `tool` (or none): not a retrieval, not a rerank.
  const plainTool = sql`coalesce(${toolCall.kind}, 'tool') = 'tool'`;
  const rows = await tx.execute(sql`
    with docs as (
      select ${turn.conversationId} as conversation_id, ${sourceId} as name,
        count(distinct ${turn.id}) as turns,
        min(coalesce(${toolCall.startedAt}, ${turn.startedAt})) as first_at
      from ${contextItem}
      join ${toolCall} on ${toolCall.id} = ${contextItem.toolCallId}
      join ${turn} on ${turn.id} = ${toolCall.turnId}
      where ${inScope} and ${sourceId} is not null and ${contextItem.kind} = 'chunk'
      group by 1, 2),
    ranked_docs as (
      select conversation_id, name,
        row_number() over (partition by conversation_id
          order by turns desc, first_at nulls last, name) as rn,
        count(*) over (partition by conversation_id)::int as total
      from docs),
    calls as (
      select ${turn.conversationId} as conversation_id,
        min(${toolCall.toolName}) filter (where ${plainTool}) as name
      from ${toolCall}
      join ${turn} on ${turn.id} = ${toolCall.turnId}
      where ${inScope}
      group by ${turn.conversationId}, ${turn.id}, ${logicalCallKey}
      -- A logical call with a retrieval row (a named retrieval tool, or the client side of one) is no topic tool.
      having bool_or(${plainTool}) and not bool_or(${toolCall.kind} = 'retrieval')),
    tools as (
      select conversation_id, name, count(*) as n from calls group by 1, 2),
    ranked_tools as (
      select conversation_id, name,
        row_number() over (partition by conversation_id order by n desc, name) as rn,
        count(*) over (partition by conversation_id)::int as total
      from tools)
    select 'document' as kind, conversation_id, name, total, rn from ranked_docs
      where rn <= ${TOPICS_SHOWN}
    union all
    select 'tool', conversation_id, name, total, rn from ranked_tools
      where rn <= ${TOPICS_SHOWN}
    order by 1, 2, 5`);
  for (const row of rows.map((r) => topicRow.parse(r))) {
    const topics = result.get(row.conversation_id);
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
 * `item_ref` among the distinct `item_ref`s of the document in the environment, by first
 * retrieval (call start, else turn start; no time sorts last) then `item_ref`. One window
 * statement, scoped to the documents of `refs`. Items with no id of their own are not chunks of
 * the catalog (`identified`) and get no number; a record is no chunk and is never numbered.
 */
export async function chunkOrdinals(
  tx: TenantTx,
  chain: LedgerContext,
  refs: readonly ChunkRef[],
): Promise<Map<string, number>> {
  const result = new Map<string, number>();
  if (refs.length === 0) return result;
  const sources = [...new Set(refs.map((r) => r.sourceId ?? ""))];
  const itemRefs = [...new Set(refs.map((r) => r.itemRef))];
  const sourceId = sql`coalesce(nullif(${contextItem.declaredC1} ->> 'ctxflow.source_id', ''), '')`;
  const rows = await tx.execute(sql`
    select source_id, item_ref, ordinal from (
      select source_id, item_ref,
        (row_number() over (partition by source_id order by first_at nulls last, item_ref))::int as ordinal
      from (
        select ${sourceId} as source_id, ${contextItem.itemRef} as item_ref,
          min(coalesce(${toolCall.startedAt}, ${turn.startedAt})) as first_at
        from ${contextItem}
        join ${toolCall} on ${toolCall.id} = ${contextItem.toolCallId}
        join ${turn} on ${turn.id} = ${toolCall.turnId}
        where ${contextItem.tenantId} = ${chain.tenantId}
          and ${contextItem.projectId} = ${chain.projectId}
          and ${contextItem.environmentId} = ${chain.environmentId}
          and ${contextItem.identified}
          and ${contextItem.kind} = 'chunk'
          and ${contextItem.sourceMd5} in ${sql`(${sql.join(
            sources.map((s) => sql`md5(${s})`),
            sql`, `,
          )})`}
          and ${sourceId} in ${inList(sources)}
        group by 1, 2) g) w
    where item_ref in ${inList(itemRefs)}`);
  for (const row of rows.map((r) => ordinalRow.parse(r))) {
    result.set(
      chunkKey(row.source_id === "" ? null : row.source_id, row.item_ref),
      row.ordinal,
    );
  }
  return result;
}

/** What a source id names: an original or a row (`source_event.kind`). */
export type SourceEventKind = (typeof sourceEvent.$inferSelect)["kind"];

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
 * `ctxflow.source_title` a retrieval declared for it (event time, then item ref), in one
 * environment or, with no environment, in the live environments of the project. A source that never declared one has
 * no entry. One statement scoped to those sources; never a computed name.
 */
export async function sourceTitles(
  tx: TenantTx,
  scope: VersionScope,
  sourceIds: readonly string[],
): Promise<Map<string, string>> {
  const result = new Map<string, string>();
  const ids = [...new Set(sourceIds)];
  if (ids.length === 0) return result;
  const byKey = new Map(ids.map((id) => [boundKey(id), id]));
  const environment =
    scope.environmentId === null
      ? sql`${contextItem.environmentId} in ${liveEnvironmentIds(scope.tenantId, scope.projectId)}`
      : sql`${contextItem.environmentId} = ${scope.environmentId}`;
  const rows = await tx.execute(sql`
    select distinct on (${contextItem.sourceKey}) ${contextItem.sourceKey} as source_key,
      ${contextItem.declaredC1} ->> 'ctxflow.source_title' as title
    from ${contextItem}
    join ${toolCall} on ${toolCall.id} = ${contextItem.toolCallId}
    join ${turn} on ${turn.id} = ${toolCall.turnId}
    where ${contextItem.tenantId} = ${scope.tenantId}
      and ${contextItem.projectId} = ${scope.projectId}
      and ${environment}
      and ${contextItem.sourceMd5} in ${sql`(${sql.join(
        ids.map((id) => sql`md5(${id})`),
        sql`, `,
      )})`}
      and ${contextItem.sourceKey} in ${inList([...byKey.keys()])}
      and nullif(${contextItem.declaredC1} ->> 'ctxflow.source_title', '') is not null
    order by ${contextItem.sourceKey},
      coalesce(${toolCall.startedAt}, ${turn.startedAt}) desc nulls last, ${contextItem.itemRef} desc`);
  for (const row of rows.map((r) => titleRow.parse(r))) {
    const id = byKey.get(row.source_key);
    if (id !== undefined) result.set(id, row.title);
  }
  return result;
}

/** SQL of `versionKey` (`shared/version-key.ts`) for a version and a hash column. */
function versionKeySql(version: SQL, hash: SQL): SQL {
  return sql`coalesce(nullif(nullif(${version}, ''), ${NO_VERSION}), nullif(${hash}, ''))`;
}

/**
 * Version series of the sources `sourceIds` (C1 `source_id`s), by source id, in one environment
 * (5.1 spec, D10). The series is the versions the ingestion read: the `source_event` rows of the
 * lineage rule (`origin = 'pipeline'`, or any origin while the environment has no pipeline), keyed
 * by `version`, else by `source_hash`, ordered by first `observed_at` then by value. Retrievals add
 * no value; a source with no `source_event` in the environment takes its series from the values
 * its retrievals declared. One window statement scoped to those sources. A source never seen has
 * no entry; with no environment the result is empty.
 *
 * `kind` is the kind of the items the ids stand for (D21): a `record` series reads `record`
 * events and `record` items, a `document` series the `document` ones, so the same id as a document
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
  const byKey = new Map(ids.map((id) => [boundKey(id), id]));
  const keys = [...byKey.keys()];
  const rows = await tx.execute(sql`
    with ingested as (
      select ${sourceEvent.sourceId} as source_key,
        nullif(nullif(${sourceEvent.version}, ''), ${NO_VERSION}) as version,
        nullif(${sourceEvent.sourceHash}, '') as hash,
        ${sourceEvent.observedAt}::timestamptz as at
      from ${sourceEvent}
      where ${sourceEvent.tenantId} = ${scope.tenantId}
        and ${sourceEvent.projectId} = ${scope.projectId}
        and ${sourceEvent.environmentId} = ${scope.environmentId}
        and ${sourceEvent.sourceId} in ${inList(keys)}
        and ${sourceEvent.kind} = ${kind}
        and (${sourceEvent.origin} = 'pipeline'
          or not (select env_has_pipeline(${scope.tenantId}, ${scope.projectId}, ${scope.environmentId})))),
    retrieved as (
      select ${contextItem.sourceKey} as source_key,
        nullif(nullif(${contextItem.declaredC1} ->> 'ctxflow.source_version', ''), ${NO_VERSION}) as version,
        nullif(${contextItem.declaredC1} ->> 'ctxflow.source_hash', '') as hash,
        coalesce(${toolCall.startedAt}, ${turn.startedAt}) as at
      from ${contextItem}
      join ${toolCall} on ${toolCall.id} = ${contextItem.toolCallId}
      join ${turn} on ${turn.id} = ${toolCall.turnId}
      where ${contextItem.tenantId} = ${scope.tenantId}
        and ${contextItem.projectId} = ${scope.projectId}
        and ${contextItem.environmentId} = ${scope.environmentId}
        and ${contextItem.sourceMd5} in ${sql`(${sql.join(
          ids.map((id) => sql`md5(${id})`),
          sql`, `,
        )})`}
        and ${contextItem.sourceKey} in ${inList(keys)}
        and (${contextItem.kind} = 'record') = ${kind === "record"}::boolean),
    seen as (
      select * from ingested
      union all
      select * from retrieved
      where source_key not in (select source_key from ingested)),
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
    const id = byKey.get(row.source_key);
    if (id === undefined) continue;
    const fact: VersionFacts = {
      value: row.by_version ? row.val : null,
      versionOrdinal: row.ordinal,
      firstSeenAt: row.first_at?.toISOString() ?? null,
    };
    const forSource = facts.get(id) ?? new Map<string, VersionFacts>();
    forSource.set(row.val, fact);
    facts.set(id, forSource);
    aliases.set(id, [
      ...(aliases.get(id) ?? []),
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
