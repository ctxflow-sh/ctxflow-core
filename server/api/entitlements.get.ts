import type { EntitlementsResponse } from "#shared/entitlements";
import { activeFeatures } from "../entitlements/catalog";
import { getEntitlements } from "../entitlements/resolve";

/**
 * What the active organization may use: plan, mode, the paid features that are on (with their
 * labels) and the limits. A limit that is absent has no limit. Usage is not included yet.
 */
export default defineEventHandler(
  async (event): Promise<EntitlementsResponse> => {
    const ent = await getEntitlements(event);
    const labels = new Map(activeFeatures().map((f) => [f.name, f.label]));
    return {
      mode: ent.mode,
      plan: ent.plan,
      features: ent.features.map((name) => ({
        name,
        label: labels.get(name) ?? name,
      })),
      limits: { ...ent.limits },
    };
  },
);
