import { z } from "zod";
import type { DeleteImpact } from "#shared/purge";
import { pendingOrganizationImpact } from "../../purge/organization";

/**
 * What "Delete now" removes for an organization that is pending deletion (`?organizationId=`; owner
 * only, as the purge): counts only, with the members by role. A deleted organization is never the
 * active one, so the id comes from the query. 403 for a member who is not an owner, 404 when it is
 * not pending.
 */
export default defineEventHandler(async (event): Promise<DeleteImpact> => {
  const { user } = await requireSession(event);
  const { organizationId } = await getValidatedQuery(
    event,
    z.object({ organizationId: z.string().min(1) }).parse,
  );
  return pendingOrganizationImpact(useDb(), organizationId, user.id);
});
