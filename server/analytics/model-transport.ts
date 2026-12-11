/**
 * The one rule of the model transport. An HTTP call whose parent is a model call (a span with an
 * LLM operation) is how the model was reached, not an operation of any tool: reads fold it under
 * the model call, and it never counts as read or write of the tool that ran before or around it.
 * The rule is the parent link, not time: an HTTP call that only overlaps a model call in time (a
 * parallel call) is a call of its own.
 *
 * Two forms of the same rule: `modelCallOf` for rows in memory, `isModelCallSql` (the carrier test)
 * and `transportOfSql` (the HTTP row test) for the SQL readers.
 */
import { sql, type SQL } from "drizzle-orm";

/** True when the row is a model call (the carrier of a model transport): it has an LLM operation. */
export const isModelCallRow = (llmOperation: string | null): boolean =>
  llmOperation !== null;

/** The model call that carries the HTTP call `http` (its parent, when that is a model call), if any. */
export function modelCallOf<
  R extends { spanId: string; llmOperation: string | null },
>(http: { parentSpanId: string | null }, rows: readonly R[]): R | undefined {
  if (http.parentSpanId === null) return undefined;
  return rows.find(
    (r) => r.spanId === http.parentSpanId && isModelCallRow(r.llmOperation),
  );
}

/** {@link isModelCallRow} in SQL, over a column expression. */
export const isModelCallSql = (llmOperation: SQL): SQL =>
  sql`${llmOperation} is not null`;

/**
 * The condition that the HTTP row `http` is transport: its parent is a row of `carriers` (a CTE of
 * model call rows with `trace_id` and `span_id`). `http` is a row alias with `trace_id` and `parent_span_id`.
 */
export const isModelTransportSql = (http: string, carriers: string): SQL => {
  const h = sql.raw(http);
  const c = sql.raw(carriers);
  return sql`exists (select 1 from ${c} d where d.trace_id = ${h}.trace_id and d.span_id = ${h}.parent_span_id)`;
};
