// SPDX-License-Identifier: LicenseRef-ctxflow-SUL
import { defineFeatureRoute } from "../utils/require-feature";
import { TEST_FEATURE } from "../entitlements/test-feature";

/** Paid route of the test build, mounted by `nitro.config.ts` only when `CTXFLOW_TEST_BUILD=1`. */
export default defineFeatureRoute(TEST_FEATURE.name, () => ({ ok: true }));
