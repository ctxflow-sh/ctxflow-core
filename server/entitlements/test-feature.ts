import type { FeatureDef } from "#shared/entitlements";

/** Paid feature that exists only in the test build (see `catalog.ts`); the paid code that uses it lives in `server/ee`. */
export const TEST_FEATURE = {
  name: "ctxflow_test_paid_feature",
  label: "Test paid feature",
} as const satisfies FeatureDef;
