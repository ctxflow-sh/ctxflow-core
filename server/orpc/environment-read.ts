import type { Permissions } from "#shared/access";
import type { MetricsQuery } from "#shared/metrics";
import type { LedgerContext } from "../ledger";
import {
  readEnvironmentSliceOf,
  type SliceRead,
} from "../utils/environment-slice";
import type { TenantContext } from "../utils/require-permission";
import { dbOf, withEnvironment } from "../utils/tenant";
import type { TenantTx } from "../utils/tenant";
import { viaH3 } from "./h3-bridge";
import type { BridgeErrors } from "./h3-bridge";

/** The permission of every read of an environment. */
export const readEnvironment: Permissions = { environment: ["read"] };

/**
 * Runs `read` over the environment as the caller, in one read-only snapshot. An unknown
 * environment is a 404 (`withEnvironment`).
 */
export function inEnvironment<T>(
  errors: BridgeErrors,
  tenant: TenantContext,
  environmentId: string,
  read: (tx: TenantTx, chain: LedgerContext) => Promise<T>,
): Promise<T> {
  return viaH3(errors, () =>
    withEnvironment(
      tenant,
      environmentId,
      (uow, chain) => read(dbOf(uow), chain),
      { snapshot: true },
    ),
  );
}

/**
 * Runs a read of an environment slice (`from`, `to`, `agent` and the rest of `query`) as the
 * caller: one read-only snapshot, and a 404 for an agent with no turn span in the window. `read`
 * also gets the caller's context (role). Another tenant's environment is a 404 as well.
 */
export function inSlice<Q extends MetricsQuery, T>(
  errors: BridgeErrors,
  tenant: TenantContext,
  environmentId: string,
  query: Q,
  read: SliceRead<Q, T>,
): Promise<T> {
  return viaH3(errors, () =>
    readEnvironmentSliceOf(tenant, environmentId, query, read),
  );
}
