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
import { contextItem, sourceEvent, toolCall, turn } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { boundKey } from "../normalize/keys";
import type { TenantTx } from "../utils/tenant";
import { logicalCallKey } from "./slice";

/** `(a, b, c)` of bound values, for an `in` list. */
function inList(values: readonly (string | number)[]): SQL {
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
 * (turns that retrieved them desc, first retrieval, `source_id`) and the non-retrieval tools it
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
      where ${inScope} and ${sourceId} is not null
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
 * the catalog (`identified`) and get no number.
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

/** Where to look for the versions of a source: the project, and one environment or all of them. */
export interface VersionScope {
  tenantId: string;
  projectId: string;
  environmentId: string | null;
}

/**
 * Versions of one source, numbered. A source whose events declare any `ctxflow.source_version`
 * tells its versions apart by that value; otherwise by `ctxflow.source_hash`.
 */
export interface SourceVersions {
  byVersion: boolean;
  /** Facts by key: the declared version, or the hash (never exposed) of a hash-keyed source. */
  facts: ReadonlyMap<string, VersionFacts>;
}

const versionRow = z.object({
  source_key: z.string(),
  by_version: z.boolean(),
  val: z.string(),
  ordinal: z.number().int(),
  first_at: z.coerce.date().nullable(),
});

/**
 * Versions of the sources `sourceIds` (C1 `source_id`s), by source id: every distinct version, in
 * the order ctxflow first saw it, from the retrievals (`ctxflow.source_version` /
 * `ctxflow.source_hash` of the items) and the source events (`version`, `source_hash`), with the
 * time of that first sight. One window statement, scoped to those sources. A source never seen
 * has no entry.
 */
export async function sourceVersions(
  tx: TenantTx,
  scope: VersionScope,
  sourceIds: readonly string[],
): Promise<Map<string, SourceVersions>> {
  const result = new Map<string, SourceVersions>();
  const ids = [...new Set(sourceIds)];
  if (ids.length === 0) return result;
  const byKey = new Map(ids.map((id) => [boundKey(id), id]));
  const keys = [...byKey.keys()];
  const inEnv = (column: SQL): SQL =>
    scope.environmentId === null
      ? sql`true`
      : sql`${column} = ${scope.environmentId}`;
  const rows = await tx.execute(sql`
    with seen as (
      select ${contextItem.sourceKey} as source_key,
        nullif(${contextItem.declaredC1} ->> 'ctxflow.source_version', '') as version,
        nullif(${contextItem.declaredC1} ->> 'ctxflow.source_hash', '') as hash,
        coalesce(${toolCall.startedAt}, ${turn.startedAt}) as at
      from ${contextItem}
      join ${toolCall} on ${toolCall.id} = ${contextItem.toolCallId}
      join ${turn} on ${turn.id} = ${toolCall.turnId}
      where ${contextItem.tenantId} = ${scope.tenantId}
        and ${contextItem.projectId} = ${scope.projectId}
        and ${inEnv(sql`${contextItem.environmentId}`)}
        and ${contextItem.sourceMd5} in ${sql`(${sql.join(
          ids.map((id) => sql`md5(${id})`),
          sql`, `,
        )})`}
        and ${contextItem.sourceKey} in ${inList(keys)}
      union all
      select ${sourceEvent.sourceId}, ${sourceEvent.version}, ${sourceEvent.sourceHash},
        ${sourceEvent.observedAt}::timestamptz
      from ${sourceEvent}
      where ${sourceEvent.tenantId} = ${scope.tenantId}
        and ${sourceEvent.projectId} = ${scope.projectId}
        and ${inEnv(sql`${sourceEvent.environmentId}`)}
        and ${sourceEvent.sourceId} in ${inList(keys)}),
    basis as (
      select source_key, bool_or(version is not null) as by_version
      from seen group by 1),
    firsts as (
      select s.source_key, b.by_version,
        case when b.by_version then s.version else s.hash end as val,
        min(s.at) as first_at
      from seen s join basis b using (source_key)
      where case when b.by_version then s.version else s.hash end is not null
      group by 1, 2, 3)
    select source_key, by_version, val,
      (row_number() over (partition by source_key order by first_at nulls last, val))::int as ordinal,
      first_at
    from firsts`);
  const facts = new Map<string, Map<string, VersionFacts>>();
  const basisOf = new Map<string, boolean>();
  for (const row of rows.map((r) => versionRow.parse(r))) {
    const id = byKey.get(row.source_key);
    if (id === undefined) continue;
    const forSource = facts.get(id) ?? new Map<string, VersionFacts>();
    forSource.set(row.val, {
      value: row.by_version ? row.val : null,
      versionOrdinal: row.ordinal,
      firstSeenAt: row.first_at?.toISOString() ?? null,
    });
    facts.set(id, forSource);
    basisOf.set(id, row.by_version);
  }
  for (const [id, map] of facts) {
    result.set(id, { byVersion: basisOf.get(id) ?? true, facts: map });
  }
  return result;
}

/**
 * Facts of the version an event carries, given its source's versions: looked up by the declared
 * `version`, or by the `hash` when the source tells its versions apart by hash. Null when the
 * source is unknown or the event names no such version.
 */
export function versionFactsOf(
  source: SourceVersions | undefined,
  version: string | null,
  hash: string | null,
): VersionFacts | null {
  if (source === undefined) return null;
  const key = source.byVersion ? version : hash;
  return key === null ? null : (source.facts.get(key) ?? null);
}
