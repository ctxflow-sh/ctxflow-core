import { sql, type SQL } from "drizzle-orm";

/**
 * Spans that play a role in a turn: an agent span, an LLM span or a tool span. Matches the WHERE of
 * index I1 (`turn_kind = 'agent' or llm_operation is not null or tool_name is not null or tool_kind
 * is not null`), so a read that narrows with it can be answered from that partial index. Columns
 * are unqualified: use it where `span` is the only table in scope.
 */
export const activityPredicate: SQL = sql`(turn_kind = 'agent' or llm_operation is not null or tool_name is not null or tool_kind is not null)`;

/** The latest version (highest `seq`) of each span of an already narrowed `source`; never the whole table. */
export function latestVersionOf(source: SQL, columns: SQL): SQL {
  return sql`select distinct on (n.tenant_id, n.project_id, n.environment_id, n.trace_id, n.span_id) ${columns} from (${source}) n order by n.tenant_id, n.project_id, n.environment_id, n.trace_id, n.span_id, n.seq desc`;
}
