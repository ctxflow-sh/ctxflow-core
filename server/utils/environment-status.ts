import { and, asc, eq } from "drizzle-orm";
import { roles, type OrgRole } from "#shared/access";
import {
  buildCapabilities,
  type SignalSeen,
} from "#shared/signal-capabilities";
import {
  deriveStatus,
  environmentKindOf,
  type EnvironmentStatus,
} from "#shared/environment-status";
import type { ApiKeySummary } from "#shared/tenancy";
import { apiKey, environment, environmentSignal } from "../db/schema";
import { apiKeySummaryColumns, toApiKeySummary } from "./api-key";
import type { TenantTx } from "./tenant";

/** Where an environment lives: the keys of the tenant filter every read below. */
export interface EnvironmentRef {
  tenantId: string;
  projectId: string;
  environmentId: string;
}

/** Signals seen and keys of every environment of a project, grouped by environment id. */
interface ProjectIngestRows {
  signals: Map<string, SignalSeen[]>;
  keys: Map<string, ApiKeySummary[]>;
}

function push<T>(map: Map<string, T[]>, id: string, item: T): void {
  const list = map.get(id);
  if (list === undefined) map.set(id, [item]);
  else list.push(item);
}

/** Signals and keys of the project's environments in two queries (`environmentId` narrows to one). */
async function readIngestRows(
  tx: TenantTx,
  tenantId: string,
  projectId: string,
  environmentId?: string,
): Promise<ProjectIngestRows> {
  const [signalRows, keyRows] = await Promise.all([
    tx
      .select({
        environmentId: environmentSignal.environmentId,
        signal: environmentSignal.signal,
        firstSeen: environmentSignal.firstSeen,
        lastSeen: environmentSignal.lastSeen,
        num: environmentSignal.coverageNum,
        den: environmentSignal.coverageDen,
      })
      .from(environmentSignal)
      .where(
        and(
          eq(environmentSignal.tenantId, tenantId),
          eq(environmentSignal.projectId, projectId),
          environmentId === undefined
            ? undefined
            : eq(environmentSignal.environmentId, environmentId),
        ),
      ),
    tx
      .select({
        environmentId: apiKey.environmentId,
        ...apiKeySummaryColumns,
      })
      .from(apiKey)
      .where(
        and(
          eq(apiKey.tenantId, tenantId),
          eq(apiKey.projectId, projectId),
          environmentId === undefined
            ? undefined
            : eq(apiKey.environmentId, environmentId),
        ),
      ),
  ]);
  const signals = new Map<string, SignalSeen[]>();
  for (const { environmentId: id, ...seen } of signalRows)
    push(signals, id, seen);
  const keys = new Map<string, ApiKeySummary[]>();
  for (const { environmentId: id, ...row } of keyRows)
    push(keys, id, toApiKeySummary(row));
  return { signals, keys };
}

/** Signals the core has seen in an environment, as `buildCapabilities` takes them. */
export async function readSignalSeen(
  tx: TenantTx,
  ref: EnvironmentRef,
): Promise<SignalSeen[]> {
  const rows = await readIngestRows(
    tx,
    ref.tenantId,
    ref.projectId,
    ref.environmentId,
  );
  return rows.signals.get(ref.environmentId) ?? [];
}

/** True when the role may read API keys: only then does the status say which key was rejected. */
function canReadKeys(role: OrgRole): boolean {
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

/**
 * Ingest status of every environment of a project (`only` narrows to one): the signals and keys
 * come from two queries for the whole project, not two per environment. No permission check:
 * callers hold `environment:read`.
 */
export async function readEnvironmentStatuses(
  tx: TenantTx,
  ctx: { tenantId: string; role: OrgRole },
  projectId: string,
  only?: string,
): Promise<
  {
    id: string;
    projectId: string;
    name: string;
    slug: string;
    createdAt: Date;
    status: EnvironmentStatus;
  }[]
> {
  const [envs, rows] = await Promise.all([
    tx
      .select()
      .from(environment)
      .where(
        and(
          eq(environment.tenantId, ctx.tenantId),
          eq(environment.projectId, projectId),
          only === undefined ? undefined : eq(environment.id, only),
        ),
      )
      .orderBy(asc(environment.createdAt)),
    readIngestRows(tx, ctx.tenantId, projectId, only),
  ]);
  const now = Date.now();
  return envs.map((env) => ({
    id: env.id,
    projectId: env.projectId,
    name: env.name,
    slug: env.slug,
    createdAt: env.createdAt,
    status: deriveStatus(
      visibleKeys(rows.keys.get(env.id) ?? [], ctx.role),
      buildCapabilities(env.id, rows.signals.get(env.id) ?? []),
      environmentKindOf(env.slug),
      now,
    ),
  }));
}
