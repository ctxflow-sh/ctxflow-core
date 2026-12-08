import { sql, type SQL } from "drizzle-orm";

/**
 * Spans that play a role in a turn: an agent span, an LLM span or a tool span. Matches the WHERE of
 * index I1 (`turn_kind = 'agent' or llm_operation is not null or tool_name is not null or tool_kind
 * is not null`), so a read that narrows with it can be answered from that partial index. Columns
 * are unqualified: use it where `span` is the only table in scope.
 */
export const activityPredicate: SQL = sql`(turn_kind = 'agent' or llm_operation is not null or tool_name is not null or tool_kind is not null)`;

/**
 * The latest version of each span of an already narrowed set: highest `seq` per
 * `(tenant, project, environment, trace_id, span_id)`.
 *
 * It must run AFTER the narrowing (`source` is the narrowed query, for example the spans of a
 * window or of a set of traces), never over the whole table: it sorts the rows it is given.
 * `source` must expose the identity columns, `seq` and every column named in `columns`.
 */
export function latestVersionOf(source: SQL, columns: SQL): SQL {
  return sql`select distinct on (n.tenant_id, n.project_id, n.environment_id, n.trace_id, n.span_id) ${columns} from (${source}) n order by n.tenant_id, n.project_id, n.environment_id, n.trace_id, n.span_id, n.seq desc`;
}

/**
 * Select-list expression `counted`: true for an LLM span that is counted in the tokens of a turn,
 * that is an LLM span (`llm_operation is not null`) without a direct LLM child that reports tokens.
 *
 * It is a window over the trace, with no self-join, so the planner cannot choose a nested loop:
 * the parents of the LLM spans that report tokens are collected per trace, and a span counts when
 * its id is not among them. A window cannot sit in a WHERE: select it in a subquery and filter
 * `where counted` outside. Run it over the latest versions of the spans of whole traces.
 */
export const countedLlmColumn: SQL = sql`(llm_operation is not null and span_id <> all(coalesce(array_agg(parent_span_id) filter (where llm_operation is not null and parent_span_id is not null and (llm_tokens_in is not null or llm_tokens_out is not null)) over (partition by tenant_id, project_id, environment_id, trace_id), '{}'::text[]))) as counted`;
