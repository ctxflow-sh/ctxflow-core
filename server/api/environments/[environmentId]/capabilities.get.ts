import { and, count, eq, max, sql } from "drizzle-orm";
import {
  capabilitiesParamsSchema,
  type EnvironmentCapabilities,
} from "#shared/capabilities";
import { UsageNotEvaluated } from "../../../semconv/generated";
import { buildCapabilities } from "#shared/signal-capabilities";
import {
  environmentSignal,
  turn,
  usageAssessment,
  usageUnevaluated,
} from "../../../db/schema";

/**
 * Signals S1-S11 of an environment: which ones the core has seen, when, with what coverage, their
 * state (`active`, `stopped`, `never_seen`, `not_collected`), the integration that unlocks the
 * ones that are not active, and what each one enables (core-architecture §2.5).
 */
export default defineEventHandler(
  async (event): Promise<EnvironmentCapabilities> => {
    const ctx = await requirePermission(event, { environment: ["read"] });
    const { environmentId } = await getValidatedRouterParams(
      event,
      capabilitiesParamsSchema.parse,
    );
    const projectId = await requireEnvironmentProject(ctx, environmentId);
    const { rows, noText } = await withTenant(
      ctx,
      async (tx) => ({
        rows: await tx
          .select({
            signal: environmentSignal.signal,
            firstSeen: environmentSignal.firstSeen,
            lastSeen: environmentSignal.lastSeen,
            num: environmentSignal.coverageNum,
            den: environmentSignal.coverageDen,
          })
          .from(environmentSignal)
          .where(
            and(
              eq(environmentSignal.tenantId, ctx.tenantId),
              eq(environmentSignal.projectId, projectId),
              eq(environmentSignal.environmentId, environmentId),
            ),
          ),
        // Turns the worker could not evaluate for lack of text (M09 T3b): kept apart from S7.
        noText: await tx
          .select({
            turns: count(),
            lastSeen: max(usageUnevaluated.sourceStartedAt),
          })
          .from(usageUnevaluated)
          .where(
            and(
              eq(usageUnevaluated.tenantId, ctx.tenantId),
              eq(usageUnevaluated.projectId, projectId),
              eq(usageUnevaluated.environmentId, environmentId),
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
          ),
      }),
      { projectId: projectId },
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
    );
  },
);
