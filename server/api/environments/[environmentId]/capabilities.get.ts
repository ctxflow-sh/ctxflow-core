import { and, eq } from "drizzle-orm";
import {
  capabilitiesParamsSchema,
  type EnvironmentCapabilities,
} from "#shared/capabilities";
import { buildCapabilities } from "#shared/signal-capabilities";
import { environmentSignal } from "../../../db/schema";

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
    const rows = await withTenant(
      ctx,
      (tx) =>
        tx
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
      { projectId: projectId },
    );
    return buildCapabilities(environmentId, rows);
  },
);
