import { and, eq } from "drizzle-orm";
import { environment } from "../db/schema";
import {
  emptyTally,
  mergeStored,
  mergeTally,
  tallyTotal,
  type IgnoredTally,
} from "../ingest/ignored";
import type { LedgerContext } from "../ledger";
import { log } from "../log";
import { background } from "./request-scope";
import { withTenant, dbOf } from "./tenant";

/**
 * Records the attributes the ingest left out in `environment.ignored_attributes`. Each
 * process writes an environment at most once a minute: counts wait in the process until then
 * (lost if it stops, so the figure is a lower bound). The first request with drops of an
 * environment in a process writes at once. Writes of several processes are merged, never skipped.
 */

/** Least time between two writes of an environment by one process. */
const WRITE_EVERY_MS = 60_000;

/** Per environment: the counts not written yet and the last write attempt of this process. */
const pending = new Map<string, { tally: IgnoredTally; tried: number }>();

/**
 * Adds the drops of an accepted request and, when the environment was not written for a minute,
 * writes what waits in the background (never delays nor fails the response). Called for every
 * accepted request, so counts left waiting are written by the next one; without drops nor
 * waiting counts it does nothing.
 */
export function recordIgnoredAttributes(
  chain: LedgerContext,
  tally: IgnoredTally,
): void {
  if (tallyTotal(tally) === 0 && !pending.has(chain.environmentId)) return;
  const entry = pending.get(chain.environmentId) ?? {
    tally: emptyTally(),
    tried: 0,
  };
  pending.set(chain.environmentId, entry);
  mergeTally(entry.tally, tally);
  const now = Date.now();
  if (tallyTotal(entry.tally) === 0 || now - entry.tried < WRITE_EVERY_MS)
    return;
  entry.tried = now;
  const batch = entry.tally;
  entry.tally = emptyTally();
  background(
    write(chain, batch, now).catch((error: unknown) => {
      mergeTally(entry.tally, batch);
      log.error("ingest: ignored attributes not recorded", {}, error);
    }),
  );
}

/**
 * Adds `tally` to the stored value, in a short transaction of its own: the row is read `FOR UPDATE`
 * and written back merged (bounded as `mergeStored` says), so concurrent writes of several
 * processes queue on the row lock and none is lost.
 */
async function write(
  chain: LedgerContext,
  tally: IgnoredTally,
  now: number,
): Promise<void> {
  return withTenant(
    chain,
    async (uow) => {
      const tx = dbOf(uow);
      const own = and(
        eq(environment.tenantId, chain.tenantId),
        eq(environment.id, chain.environmentId),
      );
      const [row] = await tx
        .select({ stored: environment.ignoredAttributes })
        .from(environment)
        .where(own)
        .for("update");
      if (row === undefined) return;
      await tx
        .update(environment)
        .set({ ignoredAttributes: mergeStored(row.stored, tally, now) })
        .where(own);
    },
    { projectId: chain.projectId },
  );
}
