/**
 * The one rule that pairs the two sides of a tool call (client and server row). Every reader that
 * counts logical calls uses it: the window counts, the turn page, omissions, health and actions.
 *
 * - Rows with the same `pair_id` of a trace are one call (handled by the caller: it is a key).
 * - A server row with no `pair_id` joins, in this order, a client row of the same trace that has no
 *   `pair_id`: (1) the client row that is its parent (the trace context crossed the wire, so the
 *   server span is a child of the client span: the client row may carry no tool name, as the MCP
 *   client span does); (2) else the innermost client row of the same tool name (a null name is
 *   `UNNAMED_TOOL`, in both forms of the rule) that contains it in time (`started_at <=
 *   server.started_at` and `ended_at >= server.ended_at`). Rows with no times never join by time.
 * - A client transport row is part of the call of its parent: every unnamed client tool row with no
 *   `pair_id` whose parent is a client tool row with no `pair_id` folds into that parent, whatever
 *   the transport (for example the MCP client span inside the named tool call that wraps it). It is
 *   not a call of its own, and a server row that joins it joins its parent instead.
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

/** The client transport rows (see the rule above), each with the span id of the client row it is part of. */
function transportHosts(clients: readonly PairRow[]): Map<string, string> {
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
 * For each client transport row and each server row with no pair id, the span id of the client row
 * whose call it is part of. Rows of different traces must not be mixed: call it once per trace.
 */
export function twinClients(rows: readonly PairRow[]): Map<string, string> {
  const clients = rows.filter((r) => r.side === "client" && r.pairId === null);
  const transports = transportHosts(clients);
  const out = new Map(transports);
  for (const s of rows) {
    if (s.side !== "server" || s.pairId !== null) continue;
    const twin = twinOf(s, clients);
    if (twin !== undefined) {
      out.set(s.spanId, transports.get(twin.spanId) ?? twin.spanId);
    }
  }
  return out;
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
 * above). Both arguments are aliases of rows that have the columns of `cols`.
 */
export function transportOfSql(
  transport: string,
  host: string,
  cols: PairColumns,
): SQL {
  const c = (col: string, alias: string) => sql.raw(`${alias}.${col}`);
  return sql`(coalesce(${c(cols.side, transport)}, 'client') = 'client' and ${c(cols.pairId, transport)} is null
        and coalesce(${c(cols.name, transport)}, ${UNNAMED_TOOL}) = ${UNNAMED_TOOL}
        and coalesce(${c(cols.side, host)}, 'client') = 'client' and ${c(cols.pairId, host)} is null
        and ${sql.raw(host)}.span_id = ${c(cols.parentSpanId, transport)}
        and ${sql.raw(host)}.span_id <> ${sql.raw(transport)}.span_id)`;
}

/**
 * A CTE list that ends with `<out>`: one row `(trace_id, span_id, client_span_id)` per client
 * transport row and per server row of `source` that joins a client row (same rule as `twinClients`). `source` is a CTE with the columns `trace_id`,
 * `span_id` and the ones named in `cols`. Names are fixed identifiers of the callers, not input.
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
  return sql`${raw} as materialized (
      select distinct on (s.trace_id, s.span_id) s.trace_id, s.span_id, c.span_id as client_span_id
      from ${src} s
      join ${src} c on c.trace_id = s.trace_id and ${twinMatchSql("c", "s", cols)}
      where ${c(cols.side, "s")} = 'server' and ${c(cols.pairId, "s")} is null
      order by s.trace_id, s.span_id, (c.span_id = ${c(cols.parentSpanId, "s")}) desc, ${c(cols.startedAt, "c")} desc nulls last, c.span_id),
    ${hosted} as materialized (
      select t.trace_id, t.span_id, h.span_id as client_span_id
      from ${src} t join ${src} h on h.trace_id = t.trace_id and ${transportOfSql("t", "h", cols)}),
    ${o} as materialized (
      select r.trace_id, r.span_id, coalesce(t.client_span_id, r.client_span_id) as client_span_id
      from ${raw} r left join ${hosted} t on t.trace_id = r.trace_id and t.span_id = r.client_span_id
      union all
      select trace_id, span_id, client_span_id from ${hosted})`;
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
