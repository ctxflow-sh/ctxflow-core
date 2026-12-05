import {
  endUserErasureResultSchema,
  type EndUserErasureResult,
} from "#shared/end-user-erasure";
import { cancelErasure } from "../../../../../erasure";
import { readEndUserRequest } from "../../../../../erasure/request";

/** Cancels the pending erasure of one end user, inside its grace period: the data comes back. */
export default defineEventHandler(
  async (event): Promise<EndUserErasureResult> => {
    const { scope, userId, requestedBy } = await readEndUserRequest(event);
    return endUserErasureResultSchema.parse(
      await cancelErasure(scope, userId, requestedBy),
    );
  },
);
