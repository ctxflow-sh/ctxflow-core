/**
 * Verification of the incremental signals (M06 T7): compares the stored S1-S6 rows of one chain
 * with `referenceSignals`, which recomputes them from the canonical rows of the whole
 * environment. O(environment); run by hand (Nitro task `normalize:verify-signals`).
 */
import { and, eq } from "drizzle-orm";
import { environmentSignal } from "../db/schema";
import type { LedgerContext } from "../ledger";
import { withTenant } from "../utils/tenant";
import { DERIVED_SIGNALS } from "../../shared/capabilities";
import { referenceSignals, type Signal, type SignalValues } from "./signals";

const isDerived = (id: string): id is Signal =>
  (DERIVED_SIGNALS as readonly string[]).includes(id);

/** Differences between the stored rows and the reference, one string per signal; empty when equal. */
export function verifySignals(chain: LedgerContext): Promise<string[]> {
  return withTenant(
    chain,
    async (tx) => {
      const stored = await tx
        .select()
        .from(environmentSignal)
        .where(
          and(
            eq(environmentSignal.tenantId, chain.tenantId),
            eq(environmentSignal.projectId, chain.projectId),
            eq(environmentSignal.environmentId, chain.environmentId),
          ),
        );
      const have = new Map<string, SignalValues>();
      for (const r of stored) {
        if (!isDerived(r.signal)) continue;
        have.set(r.signal, {
          signal: r.signal,
          firstSeen: r.firstSeen?.toISOString() ?? null,
          lastSeen: r.lastSeen?.toISOString() ?? null,
          coverageNum: r.coverageNum,
          coverageDen: r.coverageDen,
          firstSeq: r.firstSeq,
          lastSeq: r.lastSeq,
          evidenceCount: r.evidenceCount,
        });
      }
      const want = new Map(
        (await referenceSignals(tx, chain)).map((r) => [r.signal, r]),
      );
      return DERIVED_SIGNALS.flatMap((signal) => {
        const a = JSON.stringify(have.get(signal) ?? null);
        const b = JSON.stringify(want.get(signal) ?? null);
        return a === b ? [] : [`${signal}: stored ${a} reference ${b}`];
      });
    },
    { projectId: chain.projectId, snapshot: true },
  );
}
