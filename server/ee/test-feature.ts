// SPDX-License-Identifier: LicenseRef-ctxflow-SUL
import type { FeatureDef } from "#shared/entitlements";

/** Paid feature that exists only in the test build (see `server/entitlements/catalog.ts`). */
export const TEST_FEATURE = {
  name: "ctxflow_test_paid_feature",
  label: "Test paid feature",
} as const satisfies FeatureDef;
