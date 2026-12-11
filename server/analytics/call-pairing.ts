/**
 * The one rule that pairs the two sides of a tool call (client and server row). Every reader that
 * counts logical calls uses it: the window counts, the turn page, omissions, health and actions.
 *
 * - Rows with the same `pair_id` of a trace are one call (handled by the caller: it is a key).
 * - A server row with no `pair_id` joins the innermost client row of the same trace and tool name
 *   (a null name is `UNNAMED_TOOL`, in both forms of the rule)
 *   that has no `pair_id` and contains it in time (`started_at <= server.started_at` and
 *   `ended_at >= server.ended_at`). Rows with no times never join.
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
  name: string;
  side: "client" | "server";
  pairId: string | null;
  startedAt: number | null;
  endedAt: number | null;
}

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
 * For each server row with no pair id, the span id of the client row it joins. Rows of different
 * traces must not be mixed: call it once per trace.
 */
export function twinClients(rows: readonly PairRow[]): Map<string, string> {
  const clients = rows.filter((r) => r.side === "client" && r.pairId === null);
  const out = new Map<string, string>();
  for (const s of rows) {
    if (s.side !== "server" || s.pairId !== null) continue;
    if (s.startedAt === null || s.endedAt === null) continue;
    let best: PairRow | undefined;
    for (const c of clients) {
      if (containsServer(c, s) && closerThan(c, best)) best = c;
    }
    if (best !== undefined) out.set(s.spanId, best.spanId);
  }
  return out;
}

/** Column names of the source CTE of `callTwinsSql`. */
export interface PairColumns {
  name: string;
  side: string;
  pairId: string;
  startedAt: string;
  endedAt: string;
}

/**
 * A CTE `<out>` with one row `(trace_id, span_id, client_span_id)` per server row of `source` that
 * joins a client row (same rule as `twinClients`). `source` is a CTE with the columns `trace_id`,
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
  return sql`${o} as materialized (
      select distinct on (s.trace_id, s.span_id) s.trace_id, s.span_id, c.span_id as client_span_id
      from ${src} s
      join ${src} c on c.trace_id = s.trace_id and ${twinMatchSql("c", "s", cols)}
      where ${c(cols.side, "s")} = 'server' and ${c(cols.pairId, "s")} is null
      order by s.trace_id, s.span_id, ${c(cols.startedAt, "c")} desc, c.span_id)`;
}

/**
 * The condition that the row `client` is the twin of the server row `server` (same tool name, a
 * client row with no pair id that is not the server row and contains it in time). The one place of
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
  return sql`${named(client)} = ${named(server)}
        and ${c(cols.side, client)} = 'client' and ${c(cols.pairId, client)} is null and ${sql.raw(client)}.span_id <> ${sql.raw(server)}.span_id
        and ${c(cols.startedAt, client)} <= ${c(cols.startedAt, server)} and ${c(cols.endedAt, client)} >= ${c(cols.endedAt, server)}`;
}
