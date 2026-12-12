import type { AccountDeleteImpact, DeleteImpact } from "#shared/purge";
import { accountOrganizations } from "../../purge/account";
import { deleteImpact } from "../../purge/impact";

/**
 * What deleting the signed-in account removes and what blocks it: the organizations the
 * user is the only member of go with it (their counts are summed), and one where they are the only
 * owner of other members blocks it.
 */
export default defineEventHandler(
  async (event): Promise<AccountDeleteImpact> => {
    const { user } = await requireSession(event);
    const found = await accountOrganizations(useDb(), user.id);
    const total: DeleteImpact = {
      projects: 0,
      environments: 0,
      spans: 0,
      activeApiKeys: 0,
      lastIngestAt: null,
      alsoDeletesOrganizations: found.alone.map((o) => o.name),
    };
    for (const org of found.alone) {
      const impact = await withTenant(
        { tenantId: org.id },
        (tx) => deleteImpact(tx, "organization", { tenantId: org.id }),
        { snapshot: true },
      );
      total.projects = (total.projects ?? 0) + (impact.projects ?? 0);
      total.environments =
        (total.environments ?? 0) + (impact.environments ?? 0);
      total.spans += impact.spans;
      total.activeApiKeys += impact.activeApiKeys;
      if (
        impact.lastIngestAt !== null &&
        (total.lastIngestAt === null ||
          impact.lastIngestAt > total.lastIngestAt)
      ) {
        total.lastIngestAt = impact.lastIngestAt;
      }
    }
    return {
      impact: total,
      blockedBy: found.blocking.map((o) => ({
        id: o.id,
        organization: o.name,
        members: o.members,
        others: o.others,
      })),
    };
  },
);
