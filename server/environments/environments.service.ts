import {
  capToLimit,
  checkCeiling,
  type Entitlements,
} from "../entitlements/resolve";
import { notFound } from "../errors";
import type { IgnoredTally } from "../ingest/ignored";
import { tallyTotal, emptyTally, mergeTally } from "../ingest/ignored";
import type { LedgerContext } from "../ledger";
import { log } from "../log";
import { defaultLedgerRetentionDays } from "../utils/ledger-retention";
import { background } from "../utils/request-scope";
import { slugOrThrow } from "../utils/slug";
import { withEnvironment, withTenant } from "../utils/tenant";
import type { TenantContext } from "../utils/tenant-context";
import * as repo from "./environments.repo";

export type { EnvironmentRow } from "./environments.repo";

/** Ingest status of every environment of a project; 404 when the project is not the tenant's. */
export function listEnvironments(
  ctx: TenantContext,
  projectId: string,
): Promise<repo.EnvironmentStatusRow[]> {
  return withTenant(
    ctx,
    async (uow) => {
      await repo.assertProjectLive(uow, ctx.tenantId, projectId);
      return repo.listStatuses(uow, ctx, projectId);
    },
    { projectId, snapshot: true },
  );
}

/**
 * Creates an environment in a live project (the project row is locked `FOR SHARE`, so a concurrent
 * delete cannot miss it). Its ledger retention is the default, capped by the plan.
 */
export function createEnvironment(
  ctx: TenantContext,
  input: { projectId: string; name: string },
  entitlements: Entitlements,
): Promise<repo.EnvironmentRow> {
  const { projectId, name } = input;
  const slug = slugOrThrow(name);
  return withTenant(
    ctx,
    async (uow) => {
      await repo.assertProjectLive(uow, ctx.tenantId, projectId, {
        lock: true,
      });
      return repo.insert(uow, {
        tenantId: ctx.tenantId,
        projectId,
        name,
        slug,
        ledgerRetentionDays: capToLimit(
          entitlements,
          "retention.max_days",
          defaultLedgerRetentionDays(),
        ),
      });
    },
    { projectId },
  );
}

/** Renames an environment; 404 when the project has none with that id. */
export async function renameEnvironment(
  ctx: TenantContext,
  input: { projectId: string; environmentId: string; name: string },
): Promise<repo.EnvironmentRow> {
  const { projectId, environmentId, name } = input;
  const updated = await withTenant(
    ctx,
    (uow) =>
      repo.rename(
        uow,
        { tenantId: ctx.tenantId, projectId, environmentId },
        name,
      ),
    { projectId },
  );
  if (!updated) throw notFound("Environment not found");
  return updated;
}

/** The settings of an environment; 404 when there is none. */
export async function getEnvironmentSettings(
  ctx: TenantContext,
  input: { projectId: string; environmentId: string },
): Promise<{ ledgerRetentionDays: number | null }> {
  const { projectId, environmentId } = input;
  const found = await withTenant(
    ctx,
    (uow) =>
      repo.readSettings(uow, {
        tenantId: ctx.tenantId,
        projectId,
        environmentId,
      }),
    { projectId },
  );
  if (!found) throw notFound("Environment not found");
  return found;
}

/** Changes the settings of an environment; 404 for a missing one comes before the plan ceiling check. */
export function updateEnvironmentSettings(
  ctx: TenantContext,
  input: {
    projectId: string;
    environmentId: string;
    ledgerRetentionDays?: number | null;
  },
  entitlements: Entitlements,
): Promise<{ ledgerRetentionDays: number | null }> {
  const { projectId, environmentId, ...patch } = input;
  const scope = { tenantId: ctx.tenantId, projectId, environmentId };
  return withTenant(
    ctx,
    async (uow) => {
      if ((await repo.findId(uow, scope)) === undefined) {
        throw notFound("Environment not found");
      }
      checkCeiling(
        entitlements,
        "retention.max_days",
        patch.ledgerRetentionDays ?? Infinity,
      );
      const updated = await repo.updateSettings(uow, scope, patch);
      if (!updated) throw notFound("Environment not found");
      return updated;
    },
    { projectId },
  );
}

/** What deleting the environment would remove, in one consistent snapshot. */
export function environmentDeleteImpact(
  ctx: TenantContext,
  input: { projectId: string; environmentId: string },
) {
  const { projectId, environmentId } = input;
  return withTenant(
    ctx,
    (uow) =>
      repo.deleteImpact(uow, {
        tenantId: ctx.tenantId,
        projectId,
        environmentId,
      }),
    { projectId, snapshot: true },
  );
}

/**
 * Records the attributes the ingest left out in `environment.ignored_attributes`. Each
 * process writes an environment at most once a minute: counts wait in the process until then
 * (lost if it stops, so the figure is a lower bound). The first request with drops of an
 * environment in a process writes at once. Writes of several processes are merged, never skipped.
 */

/** Least time between two writes of an environment by one process. */
const WRITE_EVERY_MS = 60_000;

/** Per environment: the counts not written yet and the last write attempt of this process. */
const pending = new Map<string, { tally: IgnoredTally; tried: number }>();

/**
 * Adds the drops of an accepted request and, when the environment was not written for a minute,
 * writes what waits in the background (never delays nor fails the response). Called for every
 * accepted request, so counts left waiting are written by the next one; without drops nor
 * waiting counts it does nothing.
 */
export function recordIgnoredAttributes(
  chain: LedgerContext,
  tally: IgnoredTally,
): void {
  if (tallyTotal(tally) === 0 && !pending.has(chain.environmentId)) return;
  const entry = pending.get(chain.environmentId) ?? {
    tally: emptyTally(),
    tried: 0,
  };
  pending.set(chain.environmentId, entry);
  mergeTally(entry.tally, tally);
  const now = Date.now();
  if (tallyTotal(entry.tally) === 0 || now - entry.tried < WRITE_EVERY_MS)
    return;
  entry.tried = now;
  const batch = entry.tally;
  entry.tally = emptyTally();
  background(
    writeIgnoredAttributes(chain, batch, now).catch((error: unknown) => {
      mergeTally(entry.tally, batch);
      log.error("ingest: ignored attributes not recorded", {}, error);
    }),
  );
}

/** Adds `tally` to the stored value, in a short transaction of its own. */
function writeIgnoredAttributes(
  chain: LedgerContext,
  tally: IgnoredTally,
  now: number,
): Promise<void> {
  return withTenant(
    chain,
    (uow) => repo.mergeIgnoredAttributes(uow, chain, tally, now),
    { projectId: chain.projectId },
  );
}

/**
 * The refs of the turns of a trace, in the live environment of the caller's tenant; empty for an
 * unknown trace or an environment of another project.
 */
export function traceTurnRefs(
  ctx: TenantContext,
  input: { projectId: string; environmentId: string; traceId: string },
): Promise<string[]> {
  return withEnvironment(ctx, input.environmentId, (uow, chain) =>
    chain.projectId === input.projectId
      ? repo.traceTurnRefs(uow, chain, input.traceId)
      : Promise.resolve([]),
  );
}
