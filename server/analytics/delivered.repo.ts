/**
 * Context delivered: the chunks given to the model in a range, read from `span_document` (the
 * items a retrieval or tool span of the turn returned). A turn is the one `windowTurnCtes` counts
 * (an agent turn, or a trace with activity and no agent turn); an item counts once per turn (`item_ref` and declared `source_id`). It states what the model was handed,
 * never what it did with it. Pure function of the database: the caller opens the tenant
 * transaction (`withEnvironment`).
 */
import { sql, type SQL } from "drizzle-orm";
import { z } from "zod";
import {
  DATA_VIEW_CATALOG,
  DELIVERED_TOP_DOCUMENTS,
  appliedRange,
  available,
  unavailable,
  type DataViewQuery,
  type Delivered,
  type DeliveredContent,
} from "#shared/data-views";
import { signalGuidePath } from "#shared/docs";
import {
  missingSignalsReason,
  missingSignalsUnlockedBy,
} from "#shared/metrics";
import type { LedgerContext } from "../ledger";
import { latestSpan } from "../trace/trace.repo";
import { dbOf, type Tx } from "../utils/tenant";
import { presentSignals } from "./metrics.repo";
import { spanWindowFilters } from "./slice.repo";
import { windowTurnCtes } from "./turn-sql.repo";

/** Buckets of chunks per turn, in display order: the label and the inclusive bounds. */
const BUCKETS = [
  { label: "0", min: 0, max: 0 },
  { label: "1", min: 1, max: 1 },
  { label: "2-3", min: 2, max: 3 },
  { label: "4-6", min: 4, max: 6 },
  { label: "7+", min: 7, max: null },
] as const;

const totalsRow = z.object({
  turns: z.number().int(),
  chunks: z.number().int(),
  buckets: z.array(z.number().int()),
});
const documentRow = z.object({
  source_id: z.string(),
  title: z.string().nullable(),
  delivered: z.number().int(),
  turns: z.number().int(),
});

/**
 * The items delivered by the tool and retrieval spans of the window (index I1), one row per span
 * version and item, the latest version of each span only (applied to the rows of the window);
 * `span_id` names the call, which the turn CTEs place in a turn. `title` is the title the delivery
 * declared for the source.
 */
function deliveredBySpan(chain: LedgerContext, query: DataViewQuery): SQL {
  const window = sql.join(spanWindowFilters(chain, query), sql` and `);
  return sql`
    select span.trace_id, span.span_id, span.started_at, d.item_ref, d.kind,
      nullif(d.declared ->> 'ctxflow.source_id', '') as source_id,
      nullif(d.declared ->> 'ctxflow.source_title', '') as title
    from span
    join span_document d on d.span_id = span.id
    where ${window} and (span.tool_name is not null or span.tool_kind is not null)
      and ${latestSpan("span", chain)}`;
}

/**
 * Chunks delivered per turn in the range. `unavailable` (never 0) without S4: no retrieval gives
 * items with ids.
 */
export async function readDelivered(
  tx: Tx,
  chain: LedgerContext,
  query: DataViewQuery,
): Promise<Delivered> {
  const base = {
    environmentId: chain.environmentId,
    range: appliedRange(query.from, query.to),
  };
  const present = await presentSignals(tx, chain);
  const missing = DATA_VIEW_CATALOG.delivered.requires.filter(
    (s) => !present.has(s),
  );
  if (missing.length > 0) {
    return {
      ...base,
      result: unavailable<DeliveredContent>(
        missingSignalsReason(missing),
        missingSignalsUnlockedBy(missing),
        missing.map(signalGuidePath).find((p) => p !== null) ?? null,
      ),
    };
  }
  const buckets = sql.join(
    BUCKETS.map((b) => {
      const upper = b.max === null ? sql`true` : sql`n <= ${b.max}`;
      return sql`(count(*) filter (where n >= ${b.min} and ${upper}))::int`;
    }),
    sql`, `,
  );
  // One pass: `d` is read once and feeds both aggregates.
  const rows = await dbOf(tx).execute(sql`
    with ${windowTurnCtes(chain, query)},
    d1 as materialized (${deliveredBySpan(chain, query)}),
    -- The turn of each call: the one that started last before it (as the turn SQL assigns calls).
    sm as materialized (
      select distinct on (a.trace_id, a.span_id) a.trace_id, a.span_id, t.turn_span
      from act a join turns t on t.trace_id = a.trace_id
      where a.tool_name is not null or a.tool_kind is not null
      order by a.trace_id, a.span_id,
        (t.turn_span is not null and t.started_at <= a.started_at) desc, t.started_at desc nulls last),
    -- One row per (turn, item, declared source).
    d as materialized (
      select distinct on (sm.trace_id, sm.turn_span, d1.item_ref, d1.source_id)
        sm.trace_id, sm.turn_span, d1.item_ref, d1.kind, d1.source_id, d1.title
      from d1 join sm on sm.trace_id = d1.trace_id and sm.span_id = d1.span_id
      order by sm.trace_id, sm.turn_span, d1.item_ref, d1.source_id, d1.started_at desc nulls last),
    n_turns as (select count(*)::int as n from turns),
    per_trace as (select trace_id, turn_span, count(*)::int as n from d group by trace_id, turn_span),
    per_turn as (
      select n from per_trace
      union all
      select 0 from generate_series(1, greatest((select n from n_turns) - (select count(*) from per_trace), 0))),
    totals as (
      select (select n from n_turns) as turns, coalesce(sum(n), 0)::int as chunks,
        array[${buckets}] as buckets
      from per_turn),
    docs as (
      select source_id, (array_agg(title) filter (where title is not null))[1] as title,
        count(*)::int as delivered, count(distinct (trace_id, turn_span))::int as turns
      from d where source_id is not null and kind = 'chunk'
      group by source_id
      order by delivered desc, source_id
      limit ${DELIVERED_TOP_DOCUMENTS})
    select 'totals' as part, to_jsonb(totals) as body from totals
    union all
    select 'doc', to_jsonb(docs) from docs`);
  const totals = rows
    .filter((r) => r["part"] === "totals")
    .map((r) => r["body"]);
  const documents = rows
    .filter((r) => r["part"] === "doc")
    .map((r) => r["body"]);
  const row = totalsRow.parse(totals[0]);
  return {
    ...base,
    result: available<DeliveredContent>({
      chunks: row.chunks,
      turns: row.turns,
      perTurn: row.turns === 0 ? null : row.chunks / row.turns,
      distribution: BUCKETS.map((b, i) => ({
        label: b.label,
        turns: row.buckets[i] ?? 0,
      })),
      topDocuments: documents.map((r) => {
        const d = documentRow.parse(r);
        return {
          sourceId: d.source_id,
          sourceTitle: d.title,
          delivered: d.delivered,
          turns: d.turns,
        };
      }),
    }),
  };
}
