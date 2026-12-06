import {
  endUserSearchResultSchema,
  type EndUserSearchResult,
} from "#shared/end-user-erasure";
import { searchEndUser } from "../../../../erasure";
import { readEndUserRequest } from "../../../../erasure/request";

/**
 * What a project holds for one end user (`user.id`), per environment: traces, spans,
 * conversations and turns, and the pending erasure of that user if there is one (ADR-021).
 * Owner and admin only: the answer says whether a person is in the data.
 */
export default defineEventHandler(
  async (event): Promise<EndUserSearchResult> => {
    const { scope, userId } = await readEndUserRequest(event);
    return endUserSearchResultSchema.parse(await searchEndUser(scope, userId));
  },
);
