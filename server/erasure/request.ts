import type { H3Event } from "h3";
import {
  endUserBodySchema,
  endUserParamsSchema,
} from "#shared/end-user-erasure";
import { requirePermission } from "../utils/require-permission";

/**
 * What the end-user routes share: the caller must be allowed to erase (owner or admin), and the
 * project and the `user.id` come from the validated path and body. The tenant is the caller's.
 */
export async function readEndUserRequest(event: H3Event) {
  const ctx = await requirePermission(event, { project: ["erase"] });
  const { projectId } = await getValidatedRouterParams(
    event,
    endUserParamsSchema.parse,
  );
  const { userId } = await readValidatedBody(event, endUserBodySchema.parse);
  return {
    scope: { tenantId: ctx.tenantId, projectId },
    userId,
    requestedBy: ctx.userId,
  };
}
