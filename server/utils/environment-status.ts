import { and, asc, eq } from "drizzle-orm";
import {
  buildCapabilities,
  type SignalSeen,
} from "#shared/signal-capabilities";
import {
  deriveStatus,
  environmentKindOf,
  type EnvironmentStatus,
} from "#shared/environment-status";
import { apiKey, environment, environmentSignal } from "../db/schema";
import { apiKeySummaryColumns, toApiKeySummary } from "./api-key";
import type { TenantTx } from "./tenant";

/** Where an environment lives: the keys of the tenant filter every read below. */
export interface EnvironmentRef {
  tenantId: string;
  projectId: string;
  environmentId: string;
}

/** Signals the core has seen in an environment, as `buildCapabilities` takes them. */
export async function readSignalSeen(
  tx: TenantTx,
  ref: EnvironmentRef,
): Promise<SignalSeen[]> {
  return tx
    .select({
      signal: environmentSignal.signal,
      firstSeen: environmentSignal.firstSeen,
      lastSeen: environmentSignal.lastSeen,
      num: environmentSignal.coverageNum,
      den: environmentSignal.coverageDen,
    })
    .from(environmentSignal)
    .where(
      and(
        eq(environmentSignal.tenantId, ref.tenantId),
        eq(environmentSignal.projectId, ref.projectId),
        eq(environmentSignal.environmentId, ref.environmentId),
      ),
    );
}

/** Ingest status of one environment (no permission check: callers hold `environment:read`). */
export async function readEnvironmentStatus(
  tx: TenantTx,
  ref: EnvironmentRef,
  slug: string,
  now: number,
): Promise<EnvironmentStatus> {
  const [rows, keys] = await Promise.all([
    readSignalSeen(tx, ref),
    tx
      .select(apiKeySummaryColumns)
      .from(apiKey)
      .where(
        and(
          eq(apiKey.tenantId, ref.tenantId),
          eq(apiKey.projectId, ref.projectId),
          eq(apiKey.environmentId, ref.environmentId),
        ),
      ),
  ]);
  return deriveStatus(
    keys.map(toApiKeySummary),
    buildCapabilities(ref.environmentId, rows),
    environmentKindOf(slug),
    now,
  );
}

/** The environments of a project, oldest first. */
export function readEnvironments(
  tx: TenantTx,
  tenantId: string,
  projectId: string,
) {
  return tx
    .select()
    .from(environment)
    .where(
      and(
        eq(environment.tenantId, tenantId),
        eq(environment.projectId, projectId),
      ),
    )
    .orderBy(asc(environment.createdAt));
}
