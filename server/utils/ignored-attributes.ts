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
import { withTenant } from "./tenant";

/**
 * Records the attributes the ingest left out (ADR-015) in `environment.ignored_attributes`, at
 * most once a minute per environment: counts wait in the process until then (lost if it stops, so
 * the figure is a lower bound). The first request with drops of an environment writes at once.
 */

/** Least time between two writes of an environment. */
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
    write(chain, batch, now).then(
      (written) => {
        if (!written) mergeTally(entry.tally, batch);
      },
      (error: unknown) => {
        mergeTally(entry.tally, batch);
        log.error("ingest: ignored attributes not recorded", {}, error);
      },
    ),
  );
}

/**
 * Adds `tally` to the stored value; false (nothing written) when another process wrote it within
 * the minute. One locked read and one update, in a short transaction of its own.
 */
async function write(
  chain: LedgerContext,
  tally: IgnoredTally,
  now: number,
): Promise<boolean> {
  return withTenant(
    chain,
    async (tx) => {
      const own = and(
        eq(environment.tenantId, chain.tenantId),
        eq(environment.id, chain.environmentId),
      );
      const [row] = await tx
        .select({ stored: environment.ignoredAttributes })
        .from(environment)
        .where(own)
        .for("update");
      if (row === undefined) return true;
      const last = lastWrite(row.stored);
      if (last !== null && now - last < WRITE_EVERY_MS) return false;
      await tx
        .update(environment)
        .set({ ignoredAttributes: mergeStored(row.stored, tally, now) })
        .where(own);
      return true;
    },
    { projectId: chain.projectId },
  );
}

/** `writtenAt` of the stored value in ms; null when there is none. */
function lastWrite(stored: unknown): number | null {
  if (typeof stored !== "object" || stored === null) return null;
  const at: unknown = Reflect.get(stored, "writtenAt");
  if (typeof at !== "string") return null;
  const ms = Date.parse(at);
  return Number.isNaN(ms) ? null : ms;
}
