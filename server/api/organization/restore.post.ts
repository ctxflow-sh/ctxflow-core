import {
  restoreOrganizationBodySchema,
  type RestoreResult,
} from "#shared/purge";
import { restoreOrganization } from "../../purge/organization";

/**
 * Undoes the delete of an organization inside its grace period (owner only, as the delete). The
 * organization comes back with its projects, environments and API keys that the delete took; the
 * caller switches to it with `set-active`. 403 for who is not an owner of it, 404 when it is not
 * marked deleted, 409 once the grace period is over or its purge has started.
 */
export default defineEventHandler(async (event): Promise<RestoreResult> => {
  const { user } = await requireSession(event);
  const { organizationId } = await readValidatedBody(
    event,
    restoreOrganizationBodySchema.parse,
  );
  // A deleted organization is never the active one; the database checks that the user is an owner.
  const db = useDb();
  await restoreOrganization(db, organizationId, user.id);
  return { restored: true };
});
