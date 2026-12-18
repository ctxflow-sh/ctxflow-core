/**
 * Conversations read from `span`. A conversation is the conversation label (`labelTrace`) of the
 * spans that carry its key. The list narrows on `span_conversation_idx` (index only: key and start
 * time), orders by the first start, and only then loads and labels the traces of the page. The
 * keyset is the order, so a cursor stays valid with the same filters. Pure function of the
 * database: the caller opens the tenant transaction.
 */
import { validation } from "../errors";
import { sql, type SQL } from "drizzle-orm";
import { atOrAfterFloor } from "../db/ledger-floor";
import { z } from "zod";
import {
  MAX_ITEMS_PER_CALL,
  TOPICS_SHOWN,
  type ConversationListFilters,
  type ConversationPage,
  type ConversationSummary,
  type ConversationTopics,
  type ConversationsQuery,
  type IssueCounts,
} from "#shared/agent-read";
import {
  OMISSION_KINDS,
  type Omission,
  type OmissionKind,
} from "#shared/omissions";
import type { LedgerContext } from "../ledger";
import { decodeJsonCursor, validCursorTime } from "../utils/page";
import { dbOf, type Tx } from "../utils/tenant";
import { c6Aggregate, C6_CAPPED_REASON, withoutJit } from "./lineage.repo";
import { conversationRefOf } from "./refs.repo";
import {
  conversationOmissionKinds,
  countsByKind,
  omissionCountsOf,
  omissionsOfTurns,
} from "./omissions.repo";
import {
  agentSpanOf,
  endUserSpan,
  inAgentTurnTraces,
  inTracesWhere,
} from "./slice.repo";
import {
  agentFilter,
  NO_RETRIEVAL_ROW,
  windowTurnCtes,
  withoutNestedLoops,
} from "./turn-sql.repo";
import {
  agentRefOfTurn,
  callKindOf,
  isToolCallSpan,
  callNameOf,
  callsOfTurn,
  compareTurns,
  loadDetailTraces,
  loadItems,
  logicalKeys,
  turnViewsOf,
  type DetailSpan,
  type DetailTrace,
  type ItemRow,
  type TurnView,
} from "./turns.repo";

const NO_TOPICS: ConversationTopics = {
  documents: [],
  documentCount: 0,
  tools: [],
  toolCount: 0,
};

/**
 * The candidate conversations of the filters, as a subquery over (conversation_key, first, last):
 * the carriers of the key group by key, the agent, user and document filters narrow to the traces
 * that hold a match (candidates: the turns refine them), and the dates are conditions on the
 * aggregate. `started` bounds the first start; `active` asks that the conversation overlaps the range.
 */
function candidatesSql(
  chain: LedgerContext,
  query: ConversationListFilters,
  exact = false,
): SQL {
  const traceIn = sql.raw("s.trace_id");
  const filters: SQL[] = [];
  if (query.agent !== undefined) {
    const agent = query.agent;
    // The list refines candidates by their turns, so it takes the cheap superset; a count does not
    // refine, so it asks for the exact turn spans of the agent.
    filters.push(
      exact
        ? sql` and ${inAgentTurnTraces(chain, {}, traceIn, agent)}`
        : sql` and ${inTracesWhere(chain, {}, traceIn, (m) => agentSpanOf(m, agent))}`,
    );
  }
  if (query.user !== undefined) {
    const user = query.user;
    filters.push(
      sql` and ${inTracesWhere(chain, {}, traceIn, (m) => endUserSpan(m, user))}`,
    );
  }
  if (query.document !== undefined) {
    filters.push(sql` and s.trace_id in (select c.trace_id from span c join span_document d on d.span_id = c.id
      where c.tenant_id = ${chain.tenantId} and c.project_id = ${chain.projectId} and c.environment_id = ${chain.environmentId}
        and ${atOrAfterFloor("c", chain)} and d.kind = 'chunk' and d.declared ->> 'ctxflow.source_id' = ${query.document})`);
  }
  const active = query.dateMode === "active";
  const having = sql`${
    active
      ? sql`max(k.last_seen) >= ${query.from}::timestamptz`
      : sql`min(k.first_seen) >= ${query.from}::timestamptz`
  } and min(k.first_seen) < ${query.to}::timestamptz`;
  // The last activity: the latest start of the carriers of the key or, to say whether a conversation
  // overlaps a range (`active`), the latest end of those carriers. Both are index only on
  // `span_conversation_idx` (it holds `ended_at`).
  const last = active
    ? sql`max(coalesce(s.ended_at, s.started_at))`
    : sql`max(s.started_at)`;
  return sql`select k.conversation_key, min(k.first_seen) as first_seen, max(k.last_seen) as last_seen
    from (
      select s.conversation_key, min(s.started_at) as first_seen, ${last} as last_seen
      from span s
      where s.tenant_id = ${chain.tenantId} and s.project_id = ${chain.projectId}
        and s.environment_id = ${chain.environmentId} and ${atOrAfterFloor("s", chain)} and s.conversation_key is not null${sql.join(filters)}
      group by s.conversation_key) k
    group by k.conversation_key
    having ${having}`;
}

const totalRow = z.object({ n: z.coerce.number() });

const candidate = z.object({
  conversation_key: z.string(),
  first_seen: z.string().nullable(),
  last_seen: z.string().nullable(),
});

type Candidate = z.infer<typeof candidate>;

/** Keyset position of a conversation: its first start as the database prints it, then its key. */
function decodePosition(cursor: string): { first: string; key: string } {
  const [first, key] = decodeJsonCursor(cursor);
  if (
    typeof first !== "string" ||
    !validCursorTime(first) ||
    typeof key !== "string"
  ) {
    throw validation([], "Invalid cursor");
  }
  return { first, key };
}

/** The next batch of candidates after `after`, newest first start first. */
async function nextCandidates(
  tx: Tx,
  chain: LedgerContext,
  query: ConversationListFilters,
  after: { first: string; key: string } | null,
  limit: number,
): Promise<Candidate[]> {
  const keyset =
    after === null
      ? sql``
      : sql`where (c.first_seen, c.conversation_key) < (${after.first}::timestamptz, ${after.key})`;
  const rows = await dbOf(tx).execute(sql`
    select c.conversation_key, c.first_seen::text as first_seen, c.last_seen::text as last_seen
    from (${candidatesSql(chain, query)}) c ${keyset}
    order by c.first_seen desc nulls last, c.conversation_key desc limit ${limit}`);
  return rows.map((r) => candidate.parse(r));
}

/** The facts of the conversation that the list, the turn header and the neighbours share. */
export interface ConversationFacts {
  key: string;
  turns: TurnView[];
  traces: Map<string, DetailTrace>;
  /** Title the instrumentation declared (the newest carrier that has one); null when none. */
  title: string | null;
  topics: ConversationTopics;
  /** Omissions of every turn, by turn ref. */
  omissions: Map<string, Omission[]>;
}

/** The trace ids that carry each key of `keys`. */
async function tracesOfKeys(
  tx: Tx,
  chain: LedgerContext,
  keys: readonly string[],
): Promise<Map<string, string[]>> {
  const out = new Map<string, string[]>();
  if (keys.length === 0) return out;
  const rows = await dbOf(tx).execute(sql`
    select distinct conversation_key, trace_id from span
    where tenant_id = ${chain.tenantId} and project_id = ${chain.projectId}
      and environment_id = ${chain.environmentId} and ${atOrAfterFloor("span", chain)}
      and conversation_key in (${sql.join(
        keys.map((k) => sql`${k}`),
        sql`, `,
      )})`);
  for (const r of rows.map((x) =>
    z.object({ conversation_key: z.string(), trace_id: z.string() }).parse(x),
  )) {
    out.set(r.conversation_key, [
      ...(out.get(r.conversation_key) ?? []),
      r.trace_id,
    ]);
  }
  return out;
}

/**
 * What a conversation was about: the documents (C1 source ids of the items its retrieval calls
 * returned, most turns first, then first retrieval, then id) and the tools (every logical call with a
 * tool row, even when it also retrieves, counted once, most calls first, then name), at most {@link TOPICS_SHOWN} names each.
 */
async function topicsOf(
  tx: Tx,
  turnsByKey: ReadonlyMap<string, readonly TurnView[]>,
): Promise<Map<string, ConversationTopics>> {
  const perKey = new Map(
    [...turnsByKey].map(([key, turns]) => [
      key,
      turns.map((t) => ({ t, calls: callsOfTurn(t.trace, t.key.spanId) })),
    ]),
  );
  // One read of the items for every retrieval call of the page.
  const items = await loadItems(
    tx,
    [...perKey.values()].flatMap((perTurn) =>
      perTurn.flatMap((p) =>
        p.calls.filter((c) => callKindOf(c) === "retrieval"),
      ),
    ),
    MAX_ITEMS_PER_CALL,
  );
  const out = new Map<string, ConversationTopics>();
  for (const [key, perTurn] of perKey) {
    out.set(key, topicsOfTurns(perTurn, items));
  }
  return out;
}

/** The topics of one conversation from its turns, their calls and the items of the retrieval calls. */
function topicsOfTurns(
  perTurn: readonly { t: TurnView; calls: DetailSpan[] }[],
  items: ReadonlyMap<string, readonly ItemRow[]>,
): ConversationTopics {
  if (perTurn.length === 0) return NO_TOPICS;
  const docs = new Map<string, { turns: Set<string>; first: number }>();
  perTurn.forEach(({ t, calls }, order) => {
    for (const c of calls) {
      for (const row of items.get(c.spanId) ?? []) {
        const id = row.declared?.["ctxflow.source_id"];
        if (id === undefined || id === "" || row.kind !== "chunk") continue;
        const d = docs.get(id) ?? { turns: new Set<string>(), first: order };
        d.turns.add(t.ref);
        docs.set(id, d);
      }
    }
  });
  const tools = new Map<string, number>();
  for (const { calls } of perTurn) {
    const keys = logicalKeys(calls);
    const groups = new Map<string, typeof calls>();
    for (const c of calls) {
      const k = keys.get(c.spanId) ?? c.spanId;
      groups.set(k, [...(groups.get(k) ?? []), c]);
    }
    for (const rows of groups.values()) {
      // A logical call is a tool when one of its rows is a tool row (kind tool, or a retrieval
      // with a name of its own); a bare retrieval or rerank span with no tool is a document
      // source only. A named row gives the name, the server side first (as `actions.repo.ts`).
      const toolRows = rows.filter(isToolCallSpan);
      const toolRow =
        toolRows.find((r) => r.toolName !== null && r.toolSide === "server") ??
        toolRows.find((r) => r.toolName !== null) ??
        toolRows[0];
      if (toolRow === undefined) continue;
      const name = callNameOf(toolRow);
      tools.set(name, (tools.get(name) ?? 0) + 1);
    }
  }
  const documents = [...docs]
    .sort(
      ([a, x], [b, y]) =>
        y.turns.size - x.turns.size || x.first - y.first || (a < b ? -1 : 1),
    )
    .map(([id]) => id);
  const names = [...tools]
    .sort(([a, x], [b, y]) => y - x || (a < b ? -1 : 1))
    .map(([name]) => name);
  return {
    documents: documents.slice(0, TOPICS_SHOWN),
    documentCount: documents.length,
    tools: names.slice(0, TOPICS_SHOWN),
    toolCount: names.length,
  };
}

/**
 * Loads and labels the traces of these conversations and builds their facts. One pass over the
 * traces of all of them, so the stale items of the page are judged together.
 */
export async function conversationFacts(
  tx: Tx,
  chain: LedgerContext,
  keys: readonly string[],
  kinds: readonly OmissionKind[],
): Promise<Map<string, ConversationFacts>> {
  const traceIds = await tracesOfKeys(tx, chain, keys);
  const traces = await loadDetailTraces(
    tx,
    chain,
    [...traceIds.values()].flat(),
  );
  const turnsOf = new Map<string, TurnView[]>();
  for (const key of keys) {
    const mine = (traceIds.get(key) ?? []).flatMap((id) => {
      const trace = traces.get(id);
      return trace === undefined
        ? []
        : turnViewsOf(trace).filter((v) => v.conversationKey === key);
    });
    turnsOf.set(key, mine.sort(compareTurns));
  }
  const omissions = await omissionsOfTurns(
    tx,
    chain,
    [...turnsOf.values()].flat(),
    kinds,
  );
  const topics = await topicsOf(tx, turnsOf);
  const out = new Map<string, ConversationFacts>();
  for (const key of keys) {
    const turns = turnsOf.get(key) ?? [];
    const carriers = (traceIds.get(key) ?? []).flatMap((id) =>
      (traces.get(id)?.spans ?? []).filter(
        (s) => s.conversationKey === key && s.conversationTitle !== null,
      ),
    );
    const title =
      carriers.sort((a, b) => b.seq - a.seq)[0]?.conversationTitle ?? null;
    out.set(key, {
      key,
      turns,
      traces,
      title,
      topics: topics.get(key) ?? NO_TOPICS,
      omissions,
    });
  }
  return out;
}

/** Omissions of the conversation by kind (high confidence). */
export function conversationCounts(
  facts: ConversationFacts,
): Map<OmissionKind, number> {
  return countsByKind(
    facts.turns.flatMap((t) => facts.omissions.get(t.ref) ?? []),
  );
}

/** Whether the turns of a candidate conversation satisfy the agent, user and kind filters. */
function matchesTurnFilters(
  f: ConversationFacts,
  counts: Map<OmissionKind, number>,
  query: ConversationsQuery,
): boolean {
  // A candidate holds a match somewhere in a trace; the turns decide.
  if (f.turns.length === 0) return false;
  if (
    query.agent !== undefined &&
    !f.turns.some((t) => t.agentId === query.agent)
  )
    return false;
  if (
    query.user !== undefined &&
    !f.turns.some((t) => t.turn.endUser === query.user)
  )
    return false;
  return query.kind === undefined || (counts.get(query.kind) ?? 0) > 0;
}

/** The list item of a conversation whose turns passed the filters. */
function conversationSummaryOf(
  chain: LedgerContext,
  c: Candidate,
  f: ConversationFacts,
  counts: Map<OmissionKind, number>,
  available: Set<OmissionKind>,
  unavailable: ConversationPage["omissionKindsUnavailable"],
): ConversationSummary {
  const first = f.turns[0]!;
  return {
    id: conversationRefOf(chain.environmentId, f.key),
    ref: conversationRefOf(chain.environmentId, f.key),
    key: f.key,
    agent: agentRefOfTurn(first),
    principalRef:
      f.turns.find((t) => t.turn.endUser !== null)?.turn.endUser ?? null,
    firstSeen: new Date(
      c.first_seen ?? first.turn.startedAt ?? 0,
    ).toISOString(),
    lastSeen: new Date(c.last_seen ?? first.turn.startedAt ?? 0).toISOString(),
    turnCount: f.turns.length,
    topics: f.topics,
    title: f.title,
    omissionsByKind: omissionCountsOf(available, counts),
    omissionKindsUnavailable: unavailable,
  };
}

/**
 * The cursor of a page. A full page continues after its last item; a read that spent its batches
 * before it found a full page continues after the last candidate it scanned (`scanned`): a short
 * page is fine, a lost page is not.
 */
function nextConversationCursor(
  full: boolean,
  lastItem: ConversationSummary | undefined,
  firstText: Map<string, string>,
  scanned: { first: string; key: string } | null,
): string | null {
  const cursorOf = (p: { first: string; key: string }): string =>
    Buffer.from(JSON.stringify([p.first, p.key])).toString("base64url");
  if (full && lastItem !== undefined) {
    const lastText = firstText.get(lastItem.key);
    return lastText === undefined
      ? null
      : cursorOf({ first: lastText, key: lastItem.key });
  }
  return scanned === null ? null : cursorOf(scanned);
}

/** Adds the candidates of one batch that pass the filters to `out.items`; returns the new scan position. */
function collectBatch(
  cands: Candidate[],
  facts: Map<string, ConversationFacts>,
  start: { first: string; key: string } | null,
  out: {
    chain: LedgerContext;
    query: ConversationsQuery;
    available: Set<OmissionKind>;
    unavailable: ConversationPage["omissionKindsUnavailable"];
    items: ConversationSummary[];
    firstText: Map<string, string>;
  },
): { first: string; key: string } | null {
  let after = start;
  for (const c of cands) {
    const f = facts.get(c.conversation_key)!;
    if (c.first_seen !== null)
      after = { first: c.first_seen, key: c.conversation_key };
    const counts = conversationCounts(f);
    if (!matchesTurnFilters(f, counts, out.query)) continue;
    if (c.first_seen !== null) out.firstText.set(f.key, c.first_seen);
    out.items.push(
      conversationSummaryOf(
        out.chain,
        c,
        f,
        counts,
        out.available,
        out.unavailable,
      ),
    );
    if (out.items.length > out.query.limit) break;
  }
  return after;
}

/** Conversations of the environment `chain` that match `query`. */
export async function listConversations(
  tx: Tx,
  chain: LedgerContext,
  query: ConversationsQuery,
): Promise<ConversationPage> {
  const { available: kinds, unavailable } = await conversationOmissionKinds(
    tx,
    chain,
  );
  const empty: ConversationPage = {
    items: [],
    nextCursor: null,
    omissionKindsUnavailable: unavailable,
  };
  // A kind the environment cannot compute lists nothing: its rows would be false.
  if (query.kind !== undefined && !kinds.includes(query.kind)) return empty;
  const available = new Set(kinds);
  let after = query.cursor === undefined ? null : decodePosition(query.cursor);
  const items: ConversationSummary[] = [];
  // The first start of each item as the database prints it: a cursor keeps its microseconds.
  const firstText = new Map<string, string>();
  let exhausted = false;
  for (
    let batch = 0;
    batch < 10 && items.length <= query.limit && !exhausted;
    batch++
  ) {
    const cands = await nextCandidates(
      tx,
      chain,
      query,
      after,
      query.limit + 1,
    );
    exhausted = cands.length < query.limit + 1;
    if (cands.length === 0) break;
    const facts = await conversationFacts(
      tx,
      chain,
      cands.map((c) => c.conversation_key),
      kinds,
    );
    after = collectBatch(cands, facts, after, {
      chain,
      query,
      available,
      unavailable,
      items,
      firstText,
    });
  }
  const page = items.slice(0, query.limit);
  const nextCursor = nextConversationCursor(
    items.length > query.limit,
    page.at(-1),
    firstText,
    exhausted ? null : after,
  );
  return {
    items: page,
    nextCursor,
    omissionKindsUnavailable: unavailable,
  };
}

const countRow = z.object({ kind: z.string(), n: z.coerce.number() });

/**
 * Conversations of the filters with a stale item. C6 evaluates the window and agent first (the
 * narrowing it can use); the turns it finds stale are then looked up among the counted conversations.
 */
async function staleConversations(
  tx: Tx,
  chain: LedgerContext,
  query: ConversationListFilters,
): Promise<{ conversations: number; truncated: boolean }> {
  await withoutJit(tx);
  const agg = await c6Aggregate(tx, chain, query, { staleTurns: true });
  const truncated = agg.coverage.truncated;
  const traces = agg.staleTurns ?? [];
  if (traces.length === 0) return { conversations: 0, truncated };
  const [row] = await withoutNestedLoops(tx, () =>
    dbOf(tx).execute(sql`
      with ${windowTurnCtes(chain, query, traces)},
      conv as (select conversation_key from (${candidatesSql(chain, query, true)}) c)
      select count(distinct t.conv)::int as n from tstat t
      where t.conv in (select conversation_key from conv)${agentFilter("t", query)}`),
  );
  return { conversations: totalRow.parse(row ?? { n: 0 }).n, truncated };
}

/**
 * Of the conversations that match `query` (the list filters, no page, no kind), how many have at
 * least one omission of each kind. The counts of `no_retrieval`, `tool_failed` and `retrieval_failed`
 * come from the turns of the range in SQL (a conversation is the conversation key on the activity
 * spans of the trace of its turns); `stale_context` comes from the C6 evaluation of the window (the
 * lineage of every item): the stale turns it finds, mapped to the conversations that are counted.
 * A kind the environment cannot compute is null, never 0.
 */
export async function conversationIssueCounts(
  tx: Tx,
  chain: LedgerContext,
  query: ConversationListFilters,
): Promise<IssueCounts> {
  const { available: kinds, unavailable } = await conversationOmissionKinds(
    tx,
    chain,
  );
  const countable: OmissionKind[] = kinds.filter((k) => k !== "stale_context");
  const [total] = await withoutNestedLoops(tx, () =>
    dbOf(tx).execute(
      sql`select count(*)::int as n from (${candidatesSql(chain, query, true)}) c`,
    ),
  );
  const conversations = totalRow.parse(total ?? { n: 0 }).n;
  const counts = new Map<OmissionKind, number>();
  if (countable.length > 0) {
    const rows = await withoutNestedLoops(tx, () =>
      dbOf(tx).execute(sql`
      with ${windowTurnCtes(chain, query)},
      conv as (select conversation_key from (${candidatesSql(chain, query, true)}) c)
      select 'no_retrieval' as kind, count(distinct t.conv) as n from tstat t
        where t.conv in (select conversation_key from conv)
          and not t.has_action and ${NO_RETRIEVAL_ROW}${agentFilter("t", query)}
      union all select 'tool_failed', count(distinct f.conv) from (
        select t.conv from calls c join tstat t on t.trace_id = c.trace_id and t.turn_span is not distinct from c.turn_span
        where t.conv in (select conversation_key from conv)${agentFilter("c", query)}
        group by t.conv, c.trace_id, c.turn_span, c.lkey having bool_or(c.is_tool and c.status = 'error')) f
      union all select 'retrieval_failed', count(distinct f.conv) from (
        select t.conv from calls c join tstat t on t.trace_id = c.trace_id and t.turn_span is not distinct from c.turn_span
        where t.conv in (select conversation_key from conv)${agentFilter("c", query)}
        group by t.conv, c.trace_id, c.turn_span, c.lkey having bool_or(c.status = 'error') and not bool_or(c.is_tool)) f`),
    );
    for (const r of rows.map((x) => countRow.parse(x))) {
      const kind = OMISSION_KINDS.find((k) => k === r.kind);
      if (kind !== undefined && countable.includes(kind)) counts.set(kind, r.n);
    }
  }
  const have = new Set(countable);
  const partial: IssueCounts["partial"] = [];
  if (kinds.includes("stale_context")) {
    const stale = await staleConversations(tx, chain, query);
    counts.set("stale_context", stale.conversations);
    have.add("stale_context");
    if (stale.truncated)
      partial.push({
        kind: "stale_context",
        reason: C6_CAPPED_REASON,
      });
  }
  return {
    conversations,
    byKind: omissionCountsOf(have, counts),
    unavailable,
    partial,
  };
}
