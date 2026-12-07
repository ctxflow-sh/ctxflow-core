import {
  endUserErasureResultSchema,
  type EndUserErasureResult,
} from "#shared/end-user-erasure";
import { requestErasure } from "../../../../erasure";
import { readEndUserRequest } from "../../../../erasure/request";

/**
 * Requests the erasure of one end user's data (ADR-021): the traces where the user appears are
 * hidden at once and erased for good after the grace period; an owner or an admin can cancel
 * until then (`erase/cancel`).
 */
export default defineEventHandler(
  async (event): Promise<EndUserErasureResult> => {
    const { scope, userId, requestedBy } = await readEndUserRequest(event);
    return endUserErasureResultSchema.parse(
      await requestErasure(scope, userId, requestedBy),
    );
  },
);
