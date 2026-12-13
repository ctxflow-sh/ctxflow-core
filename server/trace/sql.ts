import { sql, type SQL } from "drizzle-orm";
import type { LedgerContext } from "../ledger";

/**
 * Spans that play a role in a turn: an agent span, an LLM span or a tool span. Matches the WHERE of
 * index I1 (`turn_kind = 'agent' or llm_operation is not null or tool_name is not null or tool_kind
 * is not null`), so a read that narrows with it can be answered from that partial index. Columns
 * are unqualified: use it where `span` is the only table in scope.
 */
export const activityPredicate: SQL = activityOf();

/** {@link activityPredicate} over the columns of the table alias `alias` (unqualified when omitted). */
export function activityOf(alias?: string): SQL {
  const c = (column: string): SQL =>
    alias === undefined ? sql.raw(column) : sql.raw(`${alias}.${column}`);
  return sql`(${c("turn_kind")} = 'agent' or ${c("llm_operation")} is not null or ${c("tool_name")} is not null or ${c("tool_kind")} is not null)`;
}

/** The latest version (highest `seq`) of each span of an already narrowed `source`; never the whole table. */
export function latestVersionOf(source: SQL, columns: SQL): SQL {
  return sql`select distinct on (n.tenant_id, n.project_id, n.environment_id, n.trace_id, n.span_id) ${columns} from (${source}) n order by n.tenant_id, n.project_id, n.environment_id, n.trace_id, n.span_id, n.seq desc`;
}

/** The chain key of a table or view with the chain-key columns, as a filter on `alias`. */
export function chainFilter(alias: string, chain: LedgerContext): SQL {
  const a = sql.raw(alias);
  return sql`${a}.tenant_id = ${chain.tenantId} and ${a}.project_id = ${chain.projectId} and ${a}.environment_id = ${chain.environmentId}`;
}

/**
 * A row `alias` of `span` that is the latest version of its span (the table keeps one row per
 * received event). One probe of `span_identity_idx`, so run it on rows that are already narrowed.
 * `anti` (default) is a `not exists`, which the planner may run as an anti join. `probe` is the same
 * test as a scalar subquery on the highest `seq`, which it always runs as one index probe per row:
 * for reads that run with nested loops off (`withoutNestedLoops`), where an anti join would scan
 * every span of the environment.
 */
export function latestSpan(
  alias: string,
  chain: LedgerContext,
  form: "anti" | "probe" = "anti",
): SQL {
  const a = sql.raw(alias);
  if (form === "probe") {
    return sql`${a}.seq >= (select max(l.seq) from span l where ${chainFilter("l", chain)}
      and l.trace_id = ${a}.trace_id and l.span_id = ${a}.span_id)`;
  }
  return sql`not exists (select 1 from span l where ${chainFilter("l", chain)}
    and l.trace_id = ${a}.trace_id and l.span_id = ${a}.span_id and l.seq > ${a}.seq)`;
}
