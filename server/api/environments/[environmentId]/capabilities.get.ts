import { and, count, eq, max, sql } from "drizzle-orm";
import { z } from "zod";
import {
  CUSTODY_KEY_ID_PATTERN,
  CUSTODY_KEY_RECENT_DAYS,
  CUSTODY_MODES,
  capabilitiesParamsSchema,
  type CustodyKeySeen,
  type EnvironmentCapabilities,
} from "#shared/capabilities";
import { inChain } from "../../../analytics/slice";
import { summarizeIgnored } from "../../../ingest/ignored";
import { UsageNotEvaluated } from "../../../semconv/generated";
import { buildCapabilities } from "#shared/signal-capabilities";
import {
  environment,
  environmentSignal,
  turn,
  usageAssessment,
  usageUnevaluated,
} from "../../../db/schema";

/**
 * Signals S1-S11 of an environment: which ones the core has seen, when, with what coverage, their
 * state (`active`, `stopped`, `never_seen`, `not_collected`), the integration that unlocks the
 * ones that are not active, and what each one enables (core-architecture §2.5). Also the custody
 * the producers declared and the attributes the ingest left out in the last 7 days (ADR-015).
 */
export default defineEventHandler(
  async (event): Promise<EnvironmentCapabilities> => {
    const ctx = await requirePermission(event, { environment: ["read"] });
    const { environmentId } = await getValidatedRouterParams(
      event,
      capabilitiesParamsSchema.parse,
    );
    const { rows, noText, custody } = await withEnvironment(
      ctx,
      environmentId,
      // The reads are queued together on the transaction's connection (one round trip).
      async (tx, chain) => {
        const rowsQuery = tx
          .select({
            signal: environmentSignal.signal,
            firstSeen: environmentSignal.firstSeen,
            lastSeen: environmentSignal.lastSeen,
            num: environmentSignal.coverageNum,
            den: environmentSignal.coverageDen,
          })
          .from(environmentSignal)
          .where(and(...inChain(environmentSignal, chain)));
        // Turns the worker could not evaluate for lack of text (M09 T3b): kept apart from S7.
        const noTextQuery = tx
          .select({
            turns: count(),
            lastSeen: max(usageUnevaluated.sourceStartedAt),
          })
          .from(usageUnevaluated)
          .where(
            and(
              ...inChain(usageUnevaluated, chain),
              eq(usageUnevaluated.reason, UsageNotEvaluated.NO_TEXT),
              // Only real turns, and a turn that also has an assessment counts as assessed.
              sql`exists (select 1 from ${turn} t where t.tenant_id = ${usageUnevaluated.tenantId}
                and t.project_id = ${usageUnevaluated.projectId}
                and t.environment_id = ${usageUnevaluated.environmentId}
                and t.trace_id = ${usageUnevaluated.turnTraceId})`,
              sql`not exists (select 1 from ${usageAssessment} a
                where a.tenant_id = ${usageUnevaluated.tenantId}
                and a.project_id = ${usageUnevaluated.projectId}
                and a.environment_id = ${usageUnevaluated.environmentId}
                and a.turn_trace_id = ${usageUnevaluated.turnTraceId})`,
            ),
          );
        const custodyQuery = tx
          .select({
            mode: environment.custodyMode,
            keys: environment.custodyKeys,
            ignored: environment.ignoredAttributes,
          })
          .from(environment)
          .where(
            and(
              eq(environment.tenantId, chain.tenantId),
              eq(environment.id, chain.environmentId),
            ),
          );
        const [rows, noText, custody] = await Promise.all([
          rowsQuery,
          noTextQuery,
          custodyQuery,
        ]);
        return { rows, noText, custody };
      },
    );
    const skipped = noText[0];
    return buildCapabilities(
      environmentId,
      rows,
      skipped?.lastSeen == null
        ? []
        : [
            {
              reason: UsageNotEvaluated.NO_TEXT,
              turns: skipped.turns,
              lastSeen: skipped.lastSeen,
            },
          ],
      CUSTODY_MODES.find((m) => m === custody[0]?.mode) ?? null,
      recentCustodyKeys(custody[0]?.keys, Date.now()),
      summarizeIgnored(custody[0]?.ignored, Date.now()),
    );
  },
);

/** Stored shape of `environment.custody_keys`: key id to its last-seen time. */
const custodyKeysSchema = z.record(z.string(), z.string());

/**
 * The key ids of `environment.custody_keys` seen within {@link CUSTODY_KEY_RECENT_DAYS} days of
 * `now`, newest first; a malformed value gives none.
 */
function recentCustodyKeys(stored: unknown, now: number): CustodyKeySeen[] {
  const parsed = custodyKeysSchema.safeParse(stored);
  if (!parsed.success) return [];
  const since = now - CUSTODY_KEY_RECENT_DAYS * 86_400_000;
  return Object.entries(parsed.data)
    .map(([keyId, lastSeen]) => ({ keyId, lastSeen, at: Date.parse(lastSeen) }))
    .filter((k) => CUSTODY_KEY_ID_PATTERN.test(k.keyId) && k.at >= since)
    .sort((a, b) => b.at - a.at)
    .map(({ keyId, lastSeen }) => ({
      keyId,
      lastSeen: new Date(Date.parse(lastSeen)).toISOString(),
    }));
}
