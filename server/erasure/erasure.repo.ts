/**
 * All I/O of the end-user erasure: the lookup of an end user's traces (`end_user_trace`,
 * `ctxflow_end_user_traces`), the request and cancel functions (`ctxflow_erasure_request`,
 * `ctxflow_erasure_cancel`, which raise the SQLSTATEs translated below), the projection again of
 * the traces a cancel brings back, and the cross-tenant steps of the sweep (`ctxflow_erasure_due`,
 * `_step`, `_finish`: SECURITY DEFINER, owner `ctxflow_purger`, migration 0079).
 */
import { and, asc, eq, inArray, sql } from "drizzle-orm";
import { z } from "zod";
import {
  MAX_TRACES_PER_LOAD,
  labelTraces,
} from "../analytics/trace-labels.repo";
import {
  endUserErasure,
  endUserErasureTrace,
  evidenceEvent,
  user,
} from "../db/schema";
import { conflict, notFound } from "../errors";
import type { LedgerContext } from "../ledger";
import { projectEvents } from "../trace/trace.repo";
import { innermostCode } from "../utils/db-errors";
import { useDb } from "../utils/db";
import {
  assertProjectInTenant,
  dbOf,
  type TenantTx,
  type Tx,
} from "../utils/tenant";
import {
  addTrace,
  finishTurns,
  labeledTraceIds,
  newTurnsAcc,
  type EndUserTurns,
  type PendingOf,
  type Scope,
} from "./erasure.rules";

/** 404 unless the project is a live project of the caller's tenant. */
export function assertProject(uow: Tx, scope: Scope): Promise<void> {
  return assertProjectInTenant(dbOf(uow), scope.tenantId, scope.projectId);
}

/** The pending erasure of the user, if any. */
export async function pendingOf(
  uow: Tx,
  scope: Scope,
  userId: string,
): Promise<PendingOf | undefined> {
  return pendingIn(dbOf(uow), scope, userId);
}

async function pendingIn(tx: TenantTx, scope: Scope, userId: string) {
  const [row] = await tx
    .select({
      id: endUserErasure.id,
      requestedAt: endUserErasure.requestedAt,
    })
    .from(endUserErasure)
    .where(
      and(
        eq(endUserErasure.tenantId, scope.tenantId),
        eq(endUserErasure.projectId, scope.projectId),
        eq(endUserErasure.userRef, userId),
        eq(endUserErasure.status, "pending"),
      ),
    );
  return row;
}

/** The pending erasures of the project, oldest first, with the name of who requested each. */
export function listPending(uow: Tx, scope: Scope) {
  return dbOf(uow)
    .select({
      userRef: endUserErasure.userRef,
      requestedAt: endUserErasure.requestedAt,
      // The name, or the email when the name is empty; null when the member no longer exists.
      requestedBy: sql<
        string | null
      >`coalesce(nullif(btrim(${user.name}), ''), ${user.email})`,
    })
    .from(endUserErasure)
    .leftJoin(user, eq(user.id, endUserErasure.requestedBy))
    .where(
      and(
        eq(endUserErasure.tenantId, scope.tenantId),
        eq(endUserErasure.projectId, scope.projectId),
        eq(endUserErasure.status, "pending"),
      ),
    )
    .orderBy(asc(endUserErasure.requestedAt), asc(endUserErasure.id));
}

/** The traces found of one environment. */
export interface FoundEnvironment extends Record<string, unknown> {
  env_id: string;
  environment: string;
  traces: number;
  trace_ids: string[];
}

/**
 * The traces of the user per environment: the ones the pending erasure hides when there is one,
 * else the ones the lookup finds.
 */
export async function foundTraces(
  uow: Tx,
  scope: Scope,
  userId: string,
  pending: boolean,
): Promise<FoundEnvironment[]> {
  const { tenantId: t, projectId: p } = scope;
  const found = pending
    ? sql`select e.id as env_id, e.name as env_name, x.trace_id
          from end_user_erasure_trace x
          join end_user_erasure r on r.id = x.erasure_id
          join environment e on e.tenant_id = x.tenant_id and e.project_id = x.project_id and e.id = x.environment_id and e.deleted_at is null
          where r.tenant_id = ${t} and r.project_id = ${p} and r.status = 'pending' and r.user_ref = ${userId}`
    : sql`select e.id as env_id, e.name as env_name, m.trace_id
          from environment e
          cross join lateral ctxflow_end_user_traces(e.tenant_id, e.project_id, e.id, ${userId}) as m(trace_id)
          where e.tenant_id = ${t} and e.project_id = ${p} and e.deleted_at is null`;
  const rows = await dbOf(uow).execute<FoundEnvironment>(sql`
    with m as (${found}),
    tr as (select env_id, env_name, count(*) as n, array_agg(trace_id) as trace_ids from m group by env_id, env_name)
    select tr.env_id, tr.env_name as environment, tr.n::int as traces, tr.trace_ids
    from tr
    order by tr.env_name`);
  return [...rows];
}

/**
 * Resolves the user's turns inside `traceIds` (already narrowed by the end-user lookup): loads
 * the latest span versions of those traces only, in chunks, and labels each trace. At most
 * `MAX_LABELED_TRACES` traces are read.
 */
export async function endUserTurns(
  uow: Tx,
  chain: LedgerContext,
  userId: string,
  traceIds: readonly string[],
): Promise<EndUserTurns> {
  const tx = dbOf(uow);
  const acc = newTurnsAcc(traceIds.length);
  const ids = labeledTraceIds(traceIds);
  for (let i = 0; i < ids.length; i += MAX_TRACES_PER_LOAD) {
    const labeled = await labelTraces(
      tx,
      chain,
      ids.slice(i, i + MAX_TRACES_PER_LOAD),
    );
    for (const { spans, labels } of labeled.values())
      addTrace(acc, userId, spans, labels);
  }
  return finishTurns(acc);
}

/** Maps the SQLSTATE the erasure functions raise to a `DomainError`; anything else is rethrown as it is. */
function translate(error: unknown, notFoundMessage: string): unknown {
  switch (innermostCode(error)) {
    case "P0002":
      return notFound(notFoundMessage);
    case "23505":
      return conflict("An erasure for this user.id is already pending");
    case "55000":
      return conflict(
        "The grace period is over or the erase started: the erasure cannot be cancelled",
      );
    default:
      return error;
  }
}

interface RequestRow extends Record<string, unknown> {
  erasure_id: string;
  environment_id: string;
}

/**
 * `ctxflow_erasure_request`: records the request, lists the traces and deletes their `span` rows.
 * Returns the environments it covered and when it was requested. 404 when nothing was found, 409
 * when a request for the user is already pending.
 */
export async function requestErasure(
  uow: Tx,
  scope: Scope,
  userId: string,
  requestedBy: string,
): Promise<{ environments: string[]; requestedAt: Date }> {
  const tx = dbOf(uow);
  try {
    const rows = await tx.execute<RequestRow>(
      sql`select erasure_id, environment_id
          from ctxflow_erasure_request(${scope.tenantId}, ${scope.projectId}, ${userId}, ${requestedBy})`,
    );
    const [row] = await tx
      .select({ requestedAt: endUserErasure.requestedAt })
      .from(endUserErasure)
      .where(eq(endUserErasure.id, rows[0]?.erasure_id ?? ""));
    return {
      environments: rows.map((r) => r.environment_id),
      requestedAt: row?.requestedAt ?? new Date(),
    };
  } catch (error) {
    throw translate(error, "Nothing found for this user.id");
  }
}

/** Traces re-projected per read of their events. */
const REPROJECT_CHUNK = 100;

/** Projects the span events of `traceIds` again (the request deleted their `span` rows). */
async function reproject(
  tx: TenantTx,
  chain: LedgerContext,
  traceIds: readonly string[],
): Promise<void> {
  for (let i = 0; i < traceIds.length; i += REPROJECT_CHUNK) {
    const events = await tx
      .select()
      .from(evidenceEvent)
      .where(
        and(
          eq(evidenceEvent.tenantId, chain.tenantId),
          eq(evidenceEvent.projectId, chain.projectId),
          eq(evidenceEvent.environmentId, chain.environmentId),
          eq(evidenceEvent.kind, "span"),
          inArray(
            evidenceEvent.traceId,
            traceIds.slice(i, i + REPROJECT_CHUNK),
          ),
        ),
      );
    await projectEvents(tx, chain, events);
  }
}

/**
 * `ctxflow_erasure_cancel`: cancels the pending erasure and projects its traces again from the
 * ledger (which was never touched). Returns the environments it covered. 404 without a pending
 * request, 409 once the grace period is over or the erase started.
 */
export async function cancelErasure(
  uow: Tx,
  scope: Scope,
  userId: string,
  cancelledBy: string,
): Promise<string[]> {
  const tx = dbOf(uow);
  try {
    // Read before the cancel forgets them.
    const pending = await pendingIn(tx, scope, userId);
    const traces =
      pending === undefined
        ? []
        : await tx
            .select({
              environmentId: endUserErasureTrace.environmentId,
              traceId: endUserErasureTrace.traceId,
            })
            .from(endUserErasureTrace)
            .where(eq(endUserErasureTrace.erasureId, pending.id));
    const rows = await tx.execute<{ environment_id: string }>(
      sql`select environment_id
          from ctxflow_erasure_cancel(${scope.tenantId}, ${scope.projectId}, ${userId}, ${cancelledBy})`,
    );
    for (const r of rows) {
      const chain = { ...scope, environmentId: r.environment_id };
      await reproject(
        tx,
        chain,
        traces
          .filter((x) => x.environmentId === r.environment_id)
          .map((x) => x.traceId),
      );
    }
    return rows.map((r) => r.environment_id);
  } catch (error) {
    throw translate(error, "No pending erasure for this user.id");
  }
}

const dueRow = z.object({
  id: z.string(),
  tenant_id: z.string(),
  project_id: z.string(),
});

const stepRow = z.object({
  rows_done: z.coerce.number(),
  complete: z.boolean(),
});

/** One due request, as the database lists it. */
export type Due = z.infer<typeof dueRow>;

/** The requests past their grace period (cross-tenant, through `ctxflow_erasure_due`). */
export async function listDue(limit: number): Promise<Due[]> {
  const rows = await useDb().execute(
    sql`select id, tenant_id, project_id from ctxflow_erasure_due(${limit})`,
  );
  return rows.map((r) => dueRow.parse(r));
}

/** One bounded step of an erasure: `complete` once nothing is left. */
export async function erasureStep(
  id: string,
  batch: number,
): Promise<{ rows: number; complete: boolean }> {
  const [row] = await useDb().execute(
    sql`select rows_done, complete from ctxflow_erasure_step(${id}, ${batch})`,
  );
  const s = stepRow.parse(row);
  return { rows: s.rows_done, complete: s.complete };
}

/** Closes the request (`ctxflow_erasure_finish`). False: a span arrived since the last step. */
export async function finishErasure(id: string): Promise<boolean> {
  const [row] = await useDb().execute(
    sql`select ctxflow_erasure_finish(${id}) as done`,
  );
  return z.object({ done: z.boolean() }).parse(row).done;
}
