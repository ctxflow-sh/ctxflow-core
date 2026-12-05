import { FEATURES, type FeatureDef } from "#shared/entitlements";
import { TEST_FEATURE } from "../ee/test-feature";

/**
 * Build-time switch (see `nitro.replace` in `nuxt.config.ts`): `true` only in the test build. In any
 * other build the branch below is removed with the test feature, and `pnpm check:bundle` fails if
 * its names are still in the output.
 */
declare const __CTXFLOW_TEST_FEATURES__: boolean;

const active: readonly FeatureDef[] = __CTXFLOW_TEST_FEATURES__
  ? [...FEATURES, TEST_FEATURE]
  : FEATURES;

/** The paid features this build knows. */
export function activeFeatures(): readonly FeatureDef[] {
  return active;
}
