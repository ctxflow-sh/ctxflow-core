/**
 * The one rule that pairs the two sides of a tool call (client and server row). Every reader that
 * counts logical calls uses it: the window counts, the turn page, omissions, health and actions.
 *
 * - Rows with the same `pair_id` of a trace are one call (it is a key).
 * - A server row with no `pair_id` joins, in this order, a client row of the same trace that has no
 *   `pair_id`: (1) the client row that is its parent (the trace context crossed the wire, so the
 *   server span is a child of the client span: the client row may carry no tool name, as the MCP
 *   client span does); (2) else the innermost client row of the same tool name (a null name is
 *   `UNNAMED_TOOL`, in both forms of the rule) that contains it in time (`started_at <=
 *   server.started_at` and `ended_at >= server.ended_at`). Rows with no times never join by time.
 * - A client transport row is part of the call of its parent: every unnamed client tool row whose
 *   parent is a client tool row folds into that parent, whatever the transport (for example the MCP
 *   client span inside the named tool call that wraps it), with a pair id or without one on either
 *   row. It is not a call of its own, and a server row that joins it joins its parent instead. When
 *   the transport has a pair id, every row with that pair id (its server side) folds into the
 *   parent too, so the call has the key of its parent.
 * - A row that pairs with nothing is a call of its own.
 *
 * Two forms of the same rule: `callTwinsSql` for the SQL readers and `twinClients` for rows in
 * memory.
 */
import { sql, type SQL } from "drizzle-orm";
import { UNNAMED_TOOL } from "#shared/agent-read";
import { RETRIEVAL_SPAN } from "../semconv/generated";

/**
 * The one definition of a tool row (a row that is a tool call, not a generic retrieval span or a
 * rerank): kind `tool`, or a retrieval with a name of its own. A retrieval with no name is the
 * generic span. `kind` is `null` for a row that is not a tool row at all.
 */
export function isToolRowOf(kind: string | null, name: string | null): boolean {
  return (
    kind === "tool" ||
    (kind === "retrieval" && name !== null && name !== RETRIEVAL_SPAN)
  );
}

/** {@link isToolRowOf} in SQL, over two column expressions (a null name is not a tool). */
export function isToolRowSql(kind: SQL, name: SQL): SQL {
  return sql`(${kind} = 'tool' or (${kind} = 'retrieval' and ${name} is not null and ${name} <> ${RETRIEVAL_SPAN}))`;
}

/** A tool row as the pairing rule sees it. Times are epoch microseconds or milliseconds. */
export interface PairRow {
  spanId: string;
  parentSpanId: string | null;
  name: string;
  side: "client" | "server";
  pairId: string | null;
  startedAt: number | null;
  endedAt: number | null;
}

/** True when the client row `c` is the parent of the server row `s` (the propagated context). */
const isParentOf = (c: PairRow, s: PairRow): boolean =>
  s.parentSpanId !== null && c.spanId === s.parentSpanId;

/** True when the client row `c` is a candidate twin of the server row `s` (same name, contains it in time). */
function containsServer(c: PairRow, s: PairRow): boolean {
  if (c.name !== s.name || c.spanId === s.spanId) return false;
  if (c.startedAt === null || c.endedAt === null) return false;
  if (s.startedAt === null || s.endedAt === null) return false;
  return c.startedAt <= s.startedAt && c.endedAt >= s.endedAt;
}

/** True when the candidate `c` starts later than `best` (the tighter twin), ties by the smaller span id. */
function closerThan(c: PairRow, best: PairRow | undefined): boolean {
  if (best === undefined) return true;
  if (c.startedAt === best.startedAt) return c.spanId < best.spanId;
  return (c.startedAt ?? 0) > (best.startedAt ?? 0);
}

/**
 * The client transport rows (see the rule above), each with the span id of the client row it is part of.
 * Transport and host may carry a pair id.
 */
function transportHosts(rows: readonly PairRow[]): Map<string, string> {
  const clients = rows.filter((r) => r.side === "client");
  const out = new Map<string, string>();
  for (const t of clients) {
    if (t.name !== UNNAMED_TOOL) continue;
    const host = clients.find((c) => isParentOf(c, t));
    if (host !== undefined) out.set(t.spanId, host.spanId);
  }
  return out;
}

/** The client row a server row with no pair id joins: its parent, else the tightest same-name row that contains it. */
function twinOf(s: PairRow, clients: readonly PairRow[]): PairRow | undefined {
  const parent = clients.find((c) => isParentOf(c, s));
  if (parent !== undefined || s.startedAt === null || s.endedAt === null) {
    return parent;
  }
  let best: PairRow | undefined;
  for (const c of clients) {
    if (containsServer(c, s) && closerThan(c, best)) best = c;
  }
  return best;
}

/**
 * For each client transport row, each row that shares the pair id of one, and each server row with no
 * pair id, the span id of the client row whose call it is part of. Rows of different traces must not
 * be mixed: call it once per trace. {@link callKeys} turns it into the key of each call.
 */
function twinClients(rows: readonly PairRow[]): Map<string, string> {
  const clients = rows.filter((r) => r.side === "client" && r.pairId === null);
  const transports = transportHosts(rows);
  const out = new Map(transports);
  const byPair = hostsByPair(rows, transports);
  for (const r of rows) {
    const found = r.pairId === null ? undefined : byPair.get(r.pairId);
    if (found !== undefined && !out.has(r.spanId)) out.set(r.spanId, found);
  }
  for (const s of rows) {
    if (s.side !== "server" || s.pairId !== null) continue;
    const twin = twinOf(s, clients);
    if (twin !== undefined) {
      out.set(s.spanId, transports.get(twin.spanId) ?? twin.spanId);
    }
  }
  return out;
}

/** The host of each pair id that a transport row carries; with several transports, the lowest span id decides (as `callTwinsSql`). */
function hostsByPair(
  rows: readonly PairRow[],
  transports: ReadonlyMap<string, string>,
): Map<string, string> {
  const byPair = new Map<string, { transport: string; host: string }>();
  for (const r of rows) {
    const host = transports.get(r.spanId);
    if (host === undefined || r.pairId === null) continue;
    const known = byPair.get(r.pairId);
    if (known === undefined || r.spanId < known.transport)
      byPair.set(r.pairId, { transport: r.spanId, host });
  }
  return new Map([...byPair].map(([pair, v]) => [pair, v.host]));
}

/**
 * The logical call of each row, as a key: the rows of one call have one key. A row that folds into a
 * client row ({@link twinClients}) has the key of that row; any other row with a pair id has
 * `pair:<pair id>`; a row with neither is its own call, `<own prefix><span id>`. `own` is the prefix
 * of the keys of calls that have no pair id (each reader names its own). One trace only.
 */
export function callKeys(
  rows: readonly PairRow[],
  own: string,
): Map<string, string> {
  const twins = twinClients(rows);
  const byId = new Map(rows.map((r) => [r.spanId, r]));
  const keyOf = (r: PairRow): string =>
    r.pairId === null ? `${own}${r.spanId}` : `pair:${r.pairId}`;
  return new Map(
    rows.map((r) => {
      const host = byId.get(twins.get(r.spanId) ?? "");
      return [r.spanId, keyOf(host ?? r)];
    }),
  );
}

/** Column names of the source CTE of `callTwinsSql`. */
export interface PairColumns {
  parentSpanId: string;
  name: string;
  side: string;
  pairId: string;
  startedAt: string;
  endedAt: string;
}

/**
 * The condition that the row `transport` is the client transport of the row `host` (see the rule
 * above). Both arguments are aliases of rows that have the columns of `cols`; either may have a pair id.
 */
export function transportOfSql(
  transport: string,
  host: string,
  cols: PairColumns,
): SQL {
  const c = (col: string, alias: string) => sql.raw(`${alias}.${col}`);
  return sql`(coalesce(${c(cols.side, transport)}, 'client') = 'client'
        and coalesce(${c(cols.name, transport)}, ${UNNAMED_TOOL}) = ${UNNAMED_TOOL}
        and coalesce(${c(cols.side, host)}, 'client') = 'client'
        and ${sql.raw(host)}.span_id = ${c(cols.parentSpanId, transport)}
        and ${sql.raw(host)}.span_id <> ${sql.raw(transport)}.span_id)`;
}

/**
 * A CTE list that ends with `<out>`: one row `(trace_id, span_id, client_span_id, host_pair_id)` per
 * client transport row, per row that shares the pair id of one, and per server row of `source` with
 * no pair id that joins a client row (same rule as `twinClients`). `client_span_id` is the client row
 * whose call the row is part of and `host_pair_id` its pair id (null when it has none).
 * `source` is a CTE with the columns `trace_id`, `span_id` and the ones named in `cols`. Names are
 * fixed identifiers of the callers, not input. {@link callKeySql} turns a row of `<out>` into the key of its call.
 */
export function callTwinsSql(
  out: string,
  source: string,
  cols: PairColumns,
): SQL {
  const o = sql.raw(out);
  const src = sql.raw(source);
  const c = (col: string, alias: string) => sql.raw(`${alias}.${col}`);
  const raw = sql.raw(`${out}_raw`);
  const hosted = sql.raw(`${out}_transport`);
  const partners = sql.raw(`${out}_partner`);
  return sql`${raw} as materialized (
      select distinct on (s.trace_id, s.span_id) s.trace_id, s.span_id, c.span_id as client_span_id
      from ${src} s
      join ${src} c on c.trace_id = s.trace_id and ${twinMatchSql("c", "s", cols)}
      where ${c(cols.side, "s")} = 'server' and ${c(cols.pairId, "s")} is null
      order by s.trace_id, s.span_id, (c.span_id = ${c(cols.parentSpanId, "s")}) desc, ${c(cols.startedAt, "c")} desc nulls last, c.span_id),
    ${hosted} as materialized (
      select t.trace_id, t.span_id, h.span_id as client_span_id, ${c(cols.pairId, "h")} as host_pair_id,
             ${c(cols.pairId, "t")} as pair_id
      from ${src} t join ${src} h on h.trace_id = t.trace_id and ${transportOfSql("t", "h", cols)}),
    ${partners} as materialized (
      select distinct on (p.trace_id, p.span_id) p.trace_id, p.span_id, t.client_span_id, t.host_pair_id
      from ${hosted} t
      join ${src} p on p.trace_id = t.trace_id and ${c(cols.pairId, "p")} = t.pair_id and p.span_id <> t.span_id
      where t.pair_id is not null
        and not exists (select 1 from ${hosted} x where x.trace_id = p.trace_id and x.span_id = p.span_id)
      order by p.trace_id, p.span_id, t.span_id),
    ${o} as materialized (
      select r.trace_id, r.span_id, coalesce(t.client_span_id, r.client_span_id) as client_span_id,
             case when t.client_span_id is not null then t.host_pair_id end as host_pair_id
      from ${raw} r left join ${hosted} t on t.trace_id = r.trace_id and t.span_id = r.client_span_id
      union all
      select trace_id, span_id, client_span_id, host_pair_id from ${hosted}
      union all
      select trace_id, span_id, client_span_id, host_pair_id from ${partners})`;
}

/**
 * The key of the logical call of the row `row`, given its (possibly missing) row `twin` of the `<out>`
 * CTE of {@link callTwinsSql} (a left join): the call of the client row it folds into (`pair:<its pair id>`,
 * else `<own prefix><its span id>`), else `pair:<its own pair id>`, else `<own prefix><its span id>`.
 * `own` is the prefix of the calls with no pair id, a SQL text literal such as `'call:'`. The SQL form of {@link callKeys}.
 */
export function callKeySql(row: string, twin: string, own: string): SQL {
  const r = sql.raw(row);
  const t = sql.raw(twin);
  const prefix = sql.raw(own);
  return sql`(case when ${t}.client_span_id is not null
                    then coalesce('pair:' || ${t}.host_pair_id, ${prefix} || ${t}.client_span_id)
                   when ${r}.pair_id is not null then 'pair:' || ${r}.pair_id
                   else ${prefix} || ${r}.span_id end)`;
}

/**
 * The condition that the row `client` is the twin of the server row `server`: a client row with no
 * pair id that is the parent of the server row, or has the same tool name and contains it in time. The one place of
 * the rule in SQL: `callTwinsSql` joins on it and per-row tests (the head row of a call) use it.
 * Both arguments are aliases of rows that have the columns of `cols`.
 */
export function twinMatchSql(
  client: string,
  server: string,
  cols: PairColumns,
): SQL {
  const c = (col: string, alias: string) => sql.raw(`${alias}.${col}`);
  const named = (alias: string) =>
    sql`coalesce(${c(cols.name, alias)}, ${UNNAMED_TOOL})`;
  return sql`(${c(cols.side, client)} = 'client' and ${c(cols.pairId, client)} is null and ${sql.raw(client)}.span_id <> ${sql.raw(server)}.span_id
        and (${sql.raw(client)}.span_id = ${c(cols.parentSpanId, server)}
          or (${named(client)} = ${named(server)}
            and ${c(cols.startedAt, client)} <= ${c(cols.startedAt, server)} and ${c(cols.endedAt, client)} >= ${c(cols.endedAt, server)})))`;
}
