import { and, eq } from "drizzle-orm";
import {
  capabilitiesParamsSchema,
  type EnvironmentCapabilities,
} from "#shared/capabilities";
import { derivedCapabilities } from "../../../analytics/derived-capabilities";
import { signalRows } from "../../../analytics/metrics";
import { summarizeIgnored } from "../../../ingest/ignored";
import { buildCapabilities } from "#shared/signal-capabilities";
import { environment } from "../../../db/schema";

/**
 * Signals S1-S11 of an environment: which ones the core has seen, when, with what coverage, their
 * state (`active`, `stopped`, `never_seen`, `not_collected`), the integration that unlocks the
 * ones that are not active, and what each one enables (core-architecture §2.5). Also the attributes
 * the ingest left out in the last 7 days (ADR-015), and the derived rows (calls, record reads and
 * record writes).
 */
export default defineEventHandler(
  async (event): Promise<EnvironmentCapabilities> => {
    const ctx = await requirePermission(event, { environment: ["read"] });
    const { environmentId } = await getValidatedRouterParams(
      event,
      capabilitiesParamsSchema.parse,
    );
    const { rows, ignored, derived } = await withEnvironment(
      ctx,
      environmentId,
      // The reads are queued together on the transaction's connection (one round trip).
      async (tx, chain) => {
        const rowsQuery = signalRows(tx, chain);
        const ignoredQuery = tx
          .select({ ignored: environment.ignoredAttributes })
          .from(environment)
          .where(
            and(
              eq(environment.tenantId, chain.tenantId),
              eq(environment.id, chain.environmentId),
            ),
          );
        const [rows, ignored, derived] = await Promise.all([
          rowsQuery,
          ignoredQuery,
          derivedCapabilities(tx, chain),
        ]);
        return { rows, ignored, derived };
      },
    );
    return buildCapabilities(
      environmentId,
      rows,
      summarizeIgnored(ignored[0]?.ignored, Date.now()),
      derived,
    );
  },
);
