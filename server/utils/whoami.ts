import { and, desc, eq } from "drizzle-orm";
import { environmentKindOf } from "#shared/environment-status";
import { whoamiResponseSchema, type WhoamiResponse } from "#shared/whoami";
import { environment, evidenceEvent, project } from "../db/schema";
import type { ApiKeyContext } from "./api-key";
import { withTenant, dbOf } from "./tenant";

/**
 * Project name, environment name and kind, and the time of the newest event of the key's environment.
 * The newest event is the last row of the chain's unique `(tenant, project, environment, seq)`
 * index: one index lookup, whatever the size of the ledger.
 */
export async function readWhoami(key: ApiKeyContext): Promise<WhoamiResponse> {
  return withTenant(
    { tenantId: key.tenantId },
    async (uow) => {
      const tx = dbOf(uow);
      const [[env], [last]] = await Promise.all([
        tx
          .select({
            project: project.name,
            environment: environment.name,
            slug: environment.slug,
          })
          .from(environment)
          .innerJoin(
            project,
            and(
              eq(project.tenantId, environment.tenantId),
              eq(project.id, environment.projectId),
            ),
          )
          .where(
            and(
              eq(environment.tenantId, key.tenantId),
              eq(environment.projectId, key.projectId),
              eq(environment.id, key.environmentId),
            ),
          ),
        tx
          .select({ receivedAt: evidenceEvent.receivedAt })
          .from(evidenceEvent)
          .where(
            and(
              eq(evidenceEvent.tenantId, key.tenantId),
              eq(evidenceEvent.projectId, key.projectId),
              eq(evidenceEvent.environmentId, key.environmentId),
            ),
          )
          .orderBy(desc(evidenceEvent.seq))
          .limit(1),
      ]);
      if (env === undefined) throw new Error("whoami: key without environment");
      return whoamiResponseSchema.parse({
        project: { name: env.project },
        environment: {
          name: env.environment,
          kind: environmentKindOf(env.slug),
        },
        lastEventAt: last?.receivedAt.toISOString() ?? null,
      });
    },
    { projectId: key.projectId },
  );
}
