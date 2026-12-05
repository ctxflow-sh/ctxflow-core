import type { H3Event } from "h3";
import { isAlwaysFree, type Gateable } from "#shared/entitlements";
import { getEntitlements, hasFeature } from "../entitlements/resolve";

/** The check behind both wrappers: throws 500 for an always-free name, 403 when the feature is off. */
async function check(event: H3Event, name: string): Promise<void> {
  if (isAlwaysFree(name)) {
    throw new Error(`"${name}" is always free and cannot be gated`);
  }
  if (!hasFeature(await getEntitlements(event), name)) {
    throw createError({
      statusCode: 403,
      statusMessage: "Feature not licensed",
      data: { code: "feature_not_licensed", feature: name },
    });
  }
}

/**
 * Throws 403 `{ code: "feature_not_licensed", feature }` unless the paid feature is on for the
 * request: it fails closed. It reads the session and, when the session has an active organization,
 * checks membership. An always-free name is a programming error: the type rejects a literal and
 * this throws for any other string. Never call it on `/v1/traces`.
 *
 * Which refusal to use: a feature that is off answers 403 `feature_not_licensed` (this function).
 * A count limit that is full answers 409 `limit_reached` (`checkLimit`). A rate or volume limit
 * (ingest, export) answers 429 with `Retry-After`.
 *
 * @public
 */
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
