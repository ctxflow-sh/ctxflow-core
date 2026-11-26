import { and, count, eq, max, sql } from "drizzle-orm";
import {
  capabilitiesParamsSchema,
  type EnvironmentCapabilities,
} from "#shared/capabilities";
import { signalRows } from "../../../analytics/metrics";
import { inChain } from "../../../analytics/slice";
import { summarizeIgnored } from "../../../ingest/ignored";
import { UsageNotEvaluated } from "../../../semconv";
import { buildCapabilities } from "#shared/signal-capabilities";
import {
  environment,
  turn,
  usageAssessment,
  usageUnevaluated,
} from "../../../db/schema";

/**
 * Signals S1-S11 of an environment: which ones the core has seen, when, with what coverage, their
 * state (`active`, `stopped`, `never_seen`, `not_collected`), the integration that unlocks the
 * ones that are not active, and what each one enables (core-architecture §2.5). Also the attributes
 * the ingest left out in the last 7 days (ADR-015).
 */
export default defineEventHandler(
  async (event): Promise<EnvironmentCapabilities> => {
    const ctx = await requirePermission(event, { environment: ["read"] });
    const { environmentId } = await getValidatedRouterParams(
      event,
      capabilitiesParamsSchema.parse,
    );
    const { rows, noText, ignored } = await withEnvironment(
      ctx,
      environmentId,
      // The reads are queued together on the transaction's connection (one round trip).
      async (tx, chain) => {
        const rowsQuery = signalRows(tx, chain);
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
        const ignoredQuery = tx
          .select({ ignored: environment.ignoredAttributes })
          .from(environment)
          .where(
            and(
              eq(environment.tenantId, chain.tenantId),
              eq(environment.id, chain.environmentId),
            ),
          );
        const [rows, noText, ignored] = await Promise.all([
          rowsQuery,
          noTextQuery,
          ignoredQuery,
        ]);
        return { rows, noText, ignored };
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
      summarizeIgnored(ignored[0]?.ignored, Date.now()),
    );
  },
);
