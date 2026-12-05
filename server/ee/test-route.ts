// SPDX-License-Identifier: LicenseRef-ctxflow-SUL
import { TEST_FEATURE } from "../entitlements/test-feature";

/** Paid route of the test build, mounted by `nuxt.config.ts` only when `CTXFLOW_BUILD_TEST_KEYRING=1`. */
export default defineFeatureRoute(TEST_FEATURE.name, () => ({ ok: true }));
