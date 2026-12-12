import type { EntitlementsResponse } from "#shared/entitlements";
import { activeFeatures } from "../entitlements/catalog";
import { getEntitlements } from "../entitlements/resolve";
import { licenseSourceConfigured } from "../license/cache";

/**
 * What the active organization may use: plan, the paid features that are on (with their
 * labels), the limits and the cert they come from. A limit that is absent has no limit.
 */
export default defineEventHandler(
  async (event): Promise<EntitlementsResponse> => {
    const ent = await getEntitlements(event);
    const labels = new Map(activeFeatures().map((f) => [f.name, f.label]));
    return {
      plan: ent.plan,
      features: ent.features.map((name) => ({
        name,
        label: labels.get(name) ?? name,
      })),
      limits: { ...ent.limits },
      license: ent.license,
      licenseSource: await licenseSourceConfigured(ent.license !== null),
    };
  },
);
