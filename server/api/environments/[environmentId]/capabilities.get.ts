import { and, eq } from "drizzle-orm";
import {
  SIGNALS,
  SIGNAL_CATALOG,
  capabilitiesParamsSchema,
  type EnvironmentCapabilities,
} from "#shared/capabilities";
import { environment, environmentSignal } from "../../../db/schema";

/**
 * Signals S1-S11 of an environment: which ones the core has seen, when, with what coverage, and
 * for the absent ones the integration that unlocks them (core-architecture §2.5).
 */
export default defineEventHandler(
  async (event): Promise<EnvironmentCapabilities> => {
    const ctx = await requirePermission(event, { environment: ["read"] });
    const { environmentId } = await getValidatedRouterParams(
      event,
      capabilitiesParamsSchema.parse,
    );
    const [env] = await withTenant(ctx, (tx) =>
      tx
        .select({ projectId: environment.projectId })
        .from(environment)
        .where(
          and(
            eq(environment.tenantId, ctx.tenantId),
            eq(environment.id, environmentId),
          ),
        ),
    );
    if (!env) {
      throw createError({
        statusCode: 404,
        statusMessage: "Environment not found",
      });
    }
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
              eq(environmentSignal.projectId, env.projectId),
              eq(environmentSignal.environmentId, environmentId),
            ),
          ),
      { projectId: env.projectId },
    );
    const seen = new Map(rows.map((r) => [r.signal, r]));
    return {
      environmentId,
      signals: SIGNALS.map((signal) => {
        const { name, unlockedBy } = SIGNAL_CATALOG[signal];
        const row = seen.get(signal);
        if (row === undefined) {
          return {
            signal,
            name,
            present: false,
            firstSeen: null,
            lastSeen: null,
            coverage: null,
            unlockedBy,
          };
        }
        return {
          signal,
          name,
          present: true,
          firstSeen: row.firstSeen?.toISOString() ?? null,
          lastSeen: row.lastSeen?.toISOString() ?? null,
          coverage:
            row.num === null || row.den === null
              ? null
              : { numerator: row.num, denominator: row.den },
          unlockedBy: null,
        };
      }),
    };
  },
);
