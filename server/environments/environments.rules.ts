import { roles, type OrgRole } from "#shared/access";
import { noIgnoredAttributes } from "#shared/capabilities";
import {
  deriveStatus,
  environmentKindOf,
  type EnvironmentStatus,
} from "#shared/environment-status";
import {
  buildCapabilities,
  type SignalSeen,
} from "#shared/signal-capabilities";
import type { ApiKeySummary } from "#shared/tenancy";

/** True when the role may read API keys: only then does the status say which key was rejected. */
export function canReadKeys(role: OrgRole): boolean {
  return roles[role].authorize({ apiKey: ["read"] }).success;
}

/** Keys as the caller may see them: without `apiKey:read` a rejection is not disclosed. */
function visibleKeys(keys: ApiKeySummary[], role: OrgRole): ApiKeySummary[] {
  return canReadKeys(role)
    ? keys
    : keys.map((k) => ({
        ...k,
        lastRejectedAt: null,
        lastRejectionReason: null,
      }));
}

/** Ingest status of one environment from its keys and the signals seen in it, as `role` may see it. */
export function statusOfEnvironment(
  env: { id: string; slug: string },
  keys: ApiKeySummary[],
  signals: SignalSeen[],
  role: OrgRole,
  now: number,
): EnvironmentStatus {
  return deriveStatus(
    visibleKeys(keys, role),
    buildCapabilities(env.id, signals, noIgnoredAttributes(), []),
    environmentKindOf(env.slug),
    now,
  );
}
