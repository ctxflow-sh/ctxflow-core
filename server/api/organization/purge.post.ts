import {
  restoreOrganizationBodySchema,
  type PurgeNowResult,
} from "#shared/purge";
import { purgeOrganizationNow } from "../../purge/organization";

/**
 * "Delete now" for an organization that is pending deletion (owner only, as the restore): marks it
 * and everything under it to be purged without waiting for the grace period and starts the purge.
 * It cannot be undone. 403 for who is not an owner of it, 404 when it is not marked deleted.
 */
export default defineEventHandler(async (event): Promise<PurgeNowResult> => {
  const { user } = await requireSession(event);
  const { organizationId } = await readValidatedBody(
    event,
    restoreOrganizationBodySchema.parse,
  );
  // A deleted organization is never the active one; the database checks that the user is an owner.
  await purgeOrganizationNow(useDb(), organizationId, user.id);
  return { purging: true };
});
