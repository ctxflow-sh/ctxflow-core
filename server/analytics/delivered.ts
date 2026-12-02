/**
 * Context delivered: the chunks given to the model in a range, read from `consulted_item` (the
 * items a retrieval or tool call of the turn returned, one row per turn and chunk with
 * `first_in_turn`). It states what the model was handed, never what it did with it. Pure function
 * of the database: the caller opens the tenant transaction (`withEnvironment`).
 */
import { sourceTitles } from "./display-facts";
import { sql } from "drizzle-orm";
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
import type { TenantTx } from "../utils/tenant";
import { presentSignals } from "./metrics";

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
  delivered: z.number().int(),
  turns: z.number().int(),
});

/** `turn` rows of the environment in the range, as a condition on the alias `t`. */
function inRange(chain: LedgerContext, query: DataViewQuery) {
  const occurred = sql`coalesce(t.started_at, t.ended_at, t.created_at)`;
  return sql`t.tenant_id = ${chain.tenantId} and t.project_id = ${chain.projectId}
    and t.environment_id = ${chain.environmentId}
    and (${query.from ?? null}::timestamptz is null or ${occurred} >= ${query.from ?? null}::timestamptz)
    and (${query.to ?? null}::timestamptz is null or ${occurred} < ${query.to ?? null}::timestamptz)`;
}

/**
 * The chunks delivered in the turns of the range, one row each (`first_in_turn` of
 * `consulted_item`: a chunk counts once per turn). Every identified item counts, of any kind
 * (chunk and record), so "chunks" here means items, but the documents delivered most are those of chunks (a record is no document); only the ones in turns of the range. One pass over the items of the environment, joined once to the turns.
 */
function delivered(chain: LedgerContext, query: DataViewQuery) {
  return sql`
    select c.turn_id, c.source_id, c.kind
    from consulted_item c join turn t on t.id = c.turn_id
    where c.tenant_id = ${chain.tenantId} and c.project_id = ${chain.projectId}
      and c.environment_id = ${chain.environmentId} and c.first_in_turn
      and ${inRange(chain, query)}`;
}

/**
 * Chunks delivered per turn in the range. `unavailable` (never 0) without S4: no retrieval gives
 * items with ids.
 */
export async function readDelivered(
  tx: TenantTx,
  chain: LedgerContext,
  query: DataViewQuery,
): Promise<Delivered> {
  const base = {
    environmentId: chain.environmentId,
    range: appliedRange(query.from ?? null, query.to ?? null),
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
  const [totals, documents] = await Promise.all([
    tx.execute(sql`
      with d as (${delivered(chain, query)}),
      per_turn as (
        select coalesce(x.n, 0)::int as n
        from turn t
        left join (select turn_id, count(*) as n from d group by turn_id) x on x.turn_id = t.id
        where ${inRange(chain, query)})
      select count(*)::int as turns, coalesce(sum(n), 0)::int as chunks,
        array[${buckets}] as buckets
      from per_turn`),
    tx.execute(sql`
      with d as (${delivered(chain, query)})
      select source_id, count(*)::int as delivered, count(distinct turn_id)::int as turns
      from d where source_id is not null and kind = 'chunk'
      group by source_id
      order by delivered desc, source_id
      limit ${DELIVERED_TOP_DOCUMENTS}`),
  ]);
  const row = totalsRow.parse(totals[0]);
  const titles = await sourceTitles(
    tx,
    chain,
    documents.map((r) => documentRow.parse(r).source_id),
  );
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
          sourceTitle: titles.get(d.source_id) ?? null,
          delivered: d.delivered,
          turns: d.turns,
        };
      }),
    }),
  };
}
