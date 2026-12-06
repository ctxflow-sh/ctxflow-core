import {
  endUserParamsSchema,
  pendingErasureListSchema,
  type PendingErasureList,
} from "#shared/end-user-erasure";
import { listPendingErasures } from "../../../../erasure";

/**
 * The pending erasures of a project (ADR-021), so one can be cancelled without searching for
 * its user again. Owner and admin only, like search and erase: it lists `user.id` values.
 */
export default defineEventHandler(
  async (event): Promise<PendingErasureList> => {
    const ctx = await requirePermission(event, { project: ["erase"] });
    const { projectId } = await getValidatedRouterParams(
      event,
      endUserParamsSchema.parse,
    );
    return pendingErasureListSchema.parse(
      await listPendingErasures({ tenantId: ctx.tenantId, projectId }),
    );
  },
);
