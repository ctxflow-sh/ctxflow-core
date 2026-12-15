import { defineEventHandler } from "h3";
import type { H3Event } from "h3";
import { isAlwaysFree, type Gateable } from "#shared/entitlements";
import { domainError } from "../errors";
import { hasFeature } from "../entitlements/resolve";
import { getEntitlements } from "./get-entitlements";

/** The check behind both wrappers: throws 500 for an always-free name, LICENSE_REQUIRED when the feature is off. */
async function check(event: H3Event, name: string): Promise<void> {
  if (isAlwaysFree(name)) {
    throw new Error(`"${name}" is always free and cannot be gated`);
  }
  if (!hasFeature(await getEntitlements(event), name)) {
    throw domainError("LICENSE_REQUIRED", undefined, {
      code: "feature_not_licensed",
      feature: name,
    });
  }
}

/** Throws LICENSE_REQUIRED (`feature_not_licensed`) unless the paid feature is on. @public */
export function requireFeature<N extends string>(
  event: H3Event,
  name: N & Gateable<N>,
): Promise<void> {
  return check(event, name);
}

/**
 * Every paid route is mounted through this: the feature is checked before `handler` runs, so a
 * missing paid module removes the feature and never unlocks it. Throws when the name is always free.
 */
export function defineFeatureRoute<N extends string, T>(
  feature: N & Gateable<N>,
  handler: (event: H3Event) => T | Promise<T>,
) {
  if (isAlwaysFree(feature)) {
    throw new Error(`"${feature}" is always free and cannot be gated`);
  }
  return defineEventHandler(async (event) => {
    await check(event, feature);
    return handler(event);
  });
}
