import { and, asc, eq } from "drizzle-orm";
import { roles, type OrgRole } from "#shared/access";
import { noIgnoredAttributes } from "#shared/capabilities";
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
import { signalRows } from "../analytics/metrics.repo";
import { apiKey, environment } from "../db/schema";
import { apiKeySummaryColumns, toApiKeySummary } from "./api-key";
import type { TenantTx } from "./tenant";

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

/**
 * Signals and keys of the project's environments (`environmentId` narrows to one). The signals are
 * the read-time probes of `span` (`signalRows`), one set per environment; the keys are one query.
 */
async function readIngestRows(
  tx: TenantTx,
  tenantId: string,
  projectId: string,
  environmentIds: readonly string[],
  environmentId?: string,
): Promise<ProjectIngestRows> {
  const [signalSets, keyRows] = await Promise.all([
    Promise.all(
      environmentIds.map(
        async (id) =>
          [
            id,
            await signalRows(tx, { tenantId, projectId, environmentId: id }),
          ] as const,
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
  const signals = new Map<string, SignalSeen[]>(signalSets);
  const keys = new Map<string, ApiKeySummary[]>();
  for (const { environmentId: id, ...row } of keyRows)
    push(keys, id, toApiKeySummary(row));
  return { signals, keys };
}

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
  const envs = await tx
    .select()
    .from(environment)
    .where(
      and(
        eq(environment.tenantId, ctx.tenantId),
        eq(environment.projectId, projectId),
        only === undefined ? undefined : eq(environment.id, only),
      ),
    )
    .orderBy(asc(environment.createdAt));
  const rows = await readIngestRows(
    tx,
    ctx.tenantId,
    projectId,
    envs.map((e) => e.id),
    only,
  );
  const now = Date.now();
  return envs.map((env) => ({
    id: env.id,
    projectId: env.projectId,
    name: env.name,
    slug: env.slug,
    createdAt: env.createdAt,
    status: deriveStatus(
      visibleKeys(rows.keys.get(env.id) ?? [], ctx.role),
      buildCapabilities(
        env.id,
        rows.signals.get(env.id) ?? [],
        noIgnoredAttributes(),
        [],
      ),
      environmentKindOf(env.slug),
      now,
    ),
  }));
}
