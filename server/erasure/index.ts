/**
 * Erasure of an end user's data by user id. The user is matched by TRACE: every trace
 * where any span carries the id (`ctxflow.end_user.id` or a compat source, the key set
 * `endUserKeys`, on any span of the trace)
 * is erased whole, so the spans of third parties inside it go too.
 *
 * Finding the traces: one indexed lookup, `end_user_trace`, which `appendSpans` writes in the
 * append transaction for every span that names a user (`ctxflow_end_user_traces`, migration 0079).
 * Search, request and sweep all use it. A span of the user appended while the request is pending
 * adds its trace to the request's list in the same transaction (a trigger, which runs before the
 * projection), so the projection skips that span and the later spans of the trace. The trigger
 * does not delete `span` rows that exist already: when the user's mark arrives after spans of other
 * services of the trace were projected, those rows stay visible until the sweep, which still
 * deletes them.
 *
 * Request: one transaction records the request, lists the traces and deletes their `span` rows
 * (the span child tables go with them). Every read is computed from `span` at read time, so there
 * is nothing else to settle. The data of other users is never touched: it stays visible. The
 * projection skips a pending erasure's traces. `span_text` and the ledger payloads stay, so a
 * cancel brings everything back: the projection writes the `span` rows of the traces again from
 * the ledger. The tombstone, the text delete and `done` come after the grace period (`sweep.ts`).
 */
import { createError } from "h3";
import { and, asc, eq, inArray, sql } from "drizzle-orm";
import { graceEnd } from "#shared/purge";
import {
  SHARED_USERS_SHOWN,
  type EndUserErasureResult,
  type EndUserSearchResult,
  type PendingErasureList,
  type SharedUser,
} from "#shared/end-user-erasure";
import {
  endUserErasure,
  endUserErasureTrace,
  evidenceEvent,
  user,
} from "../db/schema";
import { projectEvents } from "../trace/trace.repo";
import { endUserTurns } from "./user-turns";
import { innermostCode } from "../utils/db-errors";
import {
  assertProjectInTenant,
  withTenant,
  type TenantTx,
  dbOf,
} from "../utils/tenant";

/** Who asks, for what: the tenant is the caller's, never the client's. */
interface Scope {
  tenantId: string;
  projectId: string;
}

/** The pending erasure of the user, if any. */
async function pendingOf(tx: TenantTx, scope: Scope, userId: string) {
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
export function listPendingErasures(scope: Scope): Promise<PendingErasureList> {
  return withTenant(
    scope,
    async (uow) => {
      const tx = dbOf(uow);
      await assertProjectInTenant(tx, scope.tenantId, scope.projectId);
      const rows = await tx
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
      return {
        erasures: rows.flatMap((r) =>
          r.userRef === null
            ? []
            : [
                {
                  userId: r.userRef,
                  requestedBy: r.requestedBy,
                  requestedAt: r.requestedAt.toISOString(),
                  eraseAt: graceEnd(r.requestedAt).toISOString(),
                },
              ],
        ),
      };
    },
    { projectId: scope.projectId, snapshot: true },
  );
}

interface FoundRow extends Record<string, unknown> {
  env_id: string;
  environment: string;
  traces: number;
  trace_ids: string[];
}

interface CountRow extends Record<string, unknown> {
  environment: string;
  traces: number;
  spans: number;
  conversations: number;
  turns: number;
}

/**
 * What exists for the user per environment: the traces found (or, while an erasure is pending,
 * the traces it hides) and, per turn, the user's own spans, turns and conversations. The turns of
 * other users in the same traces, turns that resolve to no user and spans outside any turn are
 * reported apart (`shared`): the erasure takes them too. While an erasure is pending there is
 * nothing left to count.
 */
export function searchEndUser(
  scope: Scope,
  userId: string,
): Promise<EndUserSearchResult> {
  return withTenant(
    scope,
    async (uow) => {
      const tx = dbOf(uow);
      await assertProjectInTenant(tx, scope.tenantId, scope.projectId);
      const pending = await pendingOf(tx, scope, userId);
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
      const found_ = await tx.execute<FoundRow>(sql`
        with m as (${found}),
        tr as (select env_id, env_name, count(*) as n, array_agg(trace_id) as trace_ids from m group by env_id, env_name)
        select tr.env_id, tr.env_name as environment, tr.n::int as traces, tr.trace_ids
        from tr
        order by tr.env_name`);
      // Spans, turns and conversations are the user's own: per turn, by the shared rule of the
      // conversation pages (`labelTrace`), on the candidate traces only. The traces and the
      // pending count stay per trace (what the erasure takes). A pending erasure has deleted the
      // `span` rows, so it has no turns to resolve.
      const rows: CountRow[] = [];
      const users: SharedUser[] = [];
      let unresolvedTurns = 0;
      let partial = false;
      for (const f of found_) {
        if (pending) {
          rows.push({
            environment: f.environment,
            traces: f.traces,
            spans: 0,
            conversations: 0,
            turns: 0,
          });
          continue;
        }
        const mine = await endUserTurns(
          tx,
          { tenantId: t, projectId: p, environmentId: f.env_id },
          userId,
          f.trace_ids,
        );
        rows.push({
          environment: f.environment,
          traces: f.traces,
          spans: mine.spans,
          conversations: mine.conversations,
          turns: mine.turns,
        });
        unresolvedTurns += mine.unresolvedTurns;
        partial ||= mine.partial;
        users.push(
          ...mine.others.map((o) => ({ ...o, environment: f.environment })),
        );
      }
      users.sort(
        (a, b) =>
          b.turns - a.turns ||
          a.userRef.localeCompare(b.userRef) ||
          a.environment.localeCompare(b.environment),
      );
      return {
        userId,
        rows,
        shared: {
          users: users.slice(0, SHARED_USERS_SHOWN),
          usersMore: Math.max(0, users.length - SHARED_USERS_SHOWN),
          unresolvedTurns,
          partial,
        },
        pending: pending
          ? {
              userId,
              eraseAt: graceEnd(pending.requestedAt).toISOString(),
            }
          : null,
      };
    },
    { projectId: scope.projectId, snapshot: true },
  );
}

interface RequestRow extends Record<string, unknown> {
  erasure_id: string;
  environment_id: string;
}

/**
 * Requests the erasure: hides the data of the user at once (see the module comment). 404 when
 * nothing was found, 409 when a request for the user is already pending. Returns the time of the
 * physical erase.
 */
export async function requestErasure(
  scope: Scope,
  userId: string,
  requestedBy: string,
): Promise<EndUserErasureResult> {
  let environments: string[];
  let requestedAt: Date;
  try {
    ({ environments, requestedAt } = await withTenant(
      scope,
      async (uow) => {
        const tx = dbOf(uow);
        await assertProjectInTenant(tx, scope.tenantId, scope.projectId);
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
      },
      { projectId: scope.projectId },
    ));
  } catch (error) {
    throw mapDbError(error, "Nothing found for this user.id");
  }
  return {
    userId,
    status: "pending",
    environments: environments.length,
    eraseAt: graceEnd(requestedAt).toISOString(),
  };
}

/** Traces re-projected per read of their events. */
const REPROJECT_CHUNK = 100;

/**
 * Cancels the pending erasure inside its grace period and before the sweep started: the data
 * comes back: only the affected traces are projected again from the ledger (which was never
 * touched; the projection cursor stays).
 * 404 without a pending request, 409 once the grace period is over or the erase started.
 */
export async function cancelErasure(
  scope: Scope,
  userId: string,
  cancelledBy: string,
): Promise<EndUserErasureResult> {
  let environments: string[];
  try {
    environments = await withTenant(
      scope,
      async (uow) => {
        const tx = dbOf(uow);
        await assertProjectInTenant(tx, scope.tenantId, scope.projectId);
        // Read before the cancel forgets them.
        const pending = await pendingOf(tx, scope, userId);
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
      },
      { projectId: scope.projectId },
    );
  } catch (error) {
    throw mapDbError(error, "No pending erasure for this user.id");
  }
  return {
    userId,
    status: "cancelled",
    environments: environments.length,
    eraseAt: null,
  };
}

/** Projects the span events of `traceIds` again (the request deleted their `span` rows). */
async function reproject(
  tx: TenantTx,
  chain: Scope & { environmentId: string },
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

/** Maps the SQLSTATE the erasure functions raise to an HTTP error; anything else is rethrown. */
function mapDbError(error: unknown, notFound: string): unknown {
  switch (innermostCode(error)) {
    case "P0002":
      return createError({ statusCode: 404, statusMessage: notFound });
    case "23505":
      return createError({
        statusCode: 409,
        statusMessage: "An erasure for this user.id is already pending",
      });
    case "55000":
      return createError({
        statusCode: 409,
        statusMessage:
          "The grace period is over or the erase started: the erasure cannot be cancelled",
      });
    default:
      return error;
  }
}
