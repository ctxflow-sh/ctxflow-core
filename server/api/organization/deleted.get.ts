import type { PendingOrganization } from "#shared/purge";
import { listPendingOrganizations } from "../../purge/organization";

/**
 * The organizations of the caller, as owner, that are deleted and can still be restored
 * (`POST /api/organization/restore`), with when each one is purged.
 */
export default defineEventHandler(
  async (event): Promise<PendingOrganization[]> => {
    const { user } = await requireSession(event);
    return listPendingOrganizations(useDb(), user.id);
  },
);
