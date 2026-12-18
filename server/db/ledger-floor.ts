import { eq, gte, sql, type SQL } from "drizzle-orm";
import type { PgColumn } from "drizzle-orm/pg-core";
import { environment } from "./schema";

/** The chain of an environment read; `floor` is set when the environment has a ledger retention. */
interface FloorChain {
  floor?: string;
}

/** The floor as SQL: the UTC day `days` days back, NULL without retention; the day boundary of the sweep's cut. */
function ledgerFloorSql(days: SQL | PgColumn): SQL {
  return sql`date_trunc('day', now() at time zone 'UTC' - make_interval(days => ${days})) at time zone 'UTC'`;
}

/** The floor as an ISO instant, the form `LedgerContext.floor` holds. */
export function ledgerFloorTextSql(days: SQL | PgColumn): SQL<string | null> {
  return sql<
    string | null
  >`to_char(${ledgerFloorSql(days)} at time zone 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')`;
}

/** Raw SQL: `alias` (a constant of the caller) was received on or after the floor; `true` without one. */
export function atOrAfterFloor(alias: string, chain: FloorChain): SQL {
  return chain.floor === undefined
    ? sql`true`
    : sql`${sql.raw(alias)}.received_at >= ${chain.floor}::timestamptz`;
}

/** {@link atOrAfterFloor} on the unqualified `received_at`. */
export function receivedAtFloor(chain: FloorChain): SQL {
  return chain.floor === undefined
    ? sql`true`
    : sql`received_at >= ${chain.floor}::timestamptz`;
}

/** {@link atOrAfterFloor} for the drizzle builder; undefined without a floor. */
export function receivedAtOrAfterFloor(
  column: PgColumn,
  chain: FloorChain,
): SQL | undefined {
  return chain.floor === undefined
    ? undefined
    : gte(column, new Date(chain.floor));
}

/** The floor filter of one environment read in the same statement, for reads with no chain (the export). */
export function receivedAtOrAfterEnvironmentFloor(
  column: PgColumn,
  key: { tenantId: string; environmentId: string },
): SQL {
  const floor = sql`(select ${ledgerFloorSql(environment.ledgerRetentionDays)} from ${environment} where ${eq(environment.tenantId, key.tenantId)} and ${eq(environment.id, key.environmentId)})`;
  return sql`${column} >= coalesce(${floor}, '-infinity'::timestamptz)`;
}
