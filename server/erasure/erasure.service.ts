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
 * the ledger. The tombstone, the text delete and `done` come after the grace period (`sweepErasures`).
 */
import { graceEnd } from "#shared/purge";
import type {
  EndUserErasureResult,
  EndUserSearchResult,
  PendingErasureList,
  SharedUser,
} from "#shared/end-user-erasure";
import { log } from "../log";
import type { PurgeSweepResult } from "../purge/purge.rules";
import { deadlineReached } from "../utils/request-scope";
import { rotatedNow } from "../utils/rotated";
import { withTenant } from "../utils/tenant";
import * as erasureRepo from "./erasure.repo";
import {
  pendingList,
  searchResult,
  type Scope,
  type SearchRow,
} from "./erasure.rules";

/** The pending erasures of the project, oldest first, with the name of who requested each. */
export function listPendingErasures(scope: Scope): Promise<PendingErasureList> {
  return withTenant(
    scope,
    async (uow) => {
      await erasureRepo.assertProject(uow, scope);
      return pendingList(await erasureRepo.listPending(uow, scope));
    },
    { projectId: scope.projectId, snapshot: true },
  );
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
      await erasureRepo.assertProject(uow, scope);
      const pending = await erasureRepo.pendingOf(uow, scope, userId);
      const found = await erasureRepo.foundTraces(
        uow,
        scope,
        userId,
        pending !== undefined,
      );
      // Spans, turns and conversations are the user's own: per turn, by the shared rule of the
      // conversation pages (`labelTrace`), on the candidate traces only. The traces and the
      // pending count stay per trace (what the erasure takes). A pending erasure has deleted the
      // `span` rows, so it has no turns to resolve.
      const rows: SearchRow[] = [];
      const users: SharedUser[] = [];
      let unresolvedTurns = 0;
      let partial = false;
      for (const f of found) {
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
        const mine = await erasureRepo.endUserTurns(
          uow,
          { ...scope, environmentId: f.env_id },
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
      return searchResult(
        userId,
        rows,
        users,
        unresolvedTurns,
        partial,
        pending,
      );
    },
    { projectId: scope.projectId, snapshot: true },
  );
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
  const { environments, requestedAt } = await withTenant(
    scope,
    async (uow) => {
      await erasureRepo.assertProject(uow, scope);
      return erasureRepo.requestErasure(uow, scope, userId, requestedBy);
    },
    { projectId: scope.projectId },
  );
  return {
    userId,
    status: "pending",
    environments: environments.length,
    eraseAt: graceEnd(requestedAt).toISOString(),
  };
}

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
  const environments = await withTenant(
    scope,
    async (uow) => {
      await erasureRepo.assertProject(uow, scope);
      return erasureRepo.cancelErasure(uow, scope, userId, cancelledBy);
    },
    { projectId: scope.projectId },
  );
  return {
    userId,
    status: "cancelled",
    environments: environments.length,
    eraseAt: null,
  };
}

/** Rows one step touches at most. */
const ERASURE_BATCH = 1000;
/** Steps one run takes at most: a big backlog goes on at the next runs. */
const MAX_STEPS_PER_RUN = 200;
/** Requests listed per run. */
const DUE_LIMIT = 50;

/** What one run did (the same counters as the purge sweep). */
export type ErasureSweepResult = PurgeSweepResult;

/**
 * Steps one erasure until the database says nothing is left (or the budget or the deadline ends
 * the run) and closes it. True when it is done.
 */
async function eraseOne(
  d: erasureRepo.Due,
  result: ErasureSweepResult,
): Promise<boolean> {
  let complete = false;
  while (!complete && !deadlineReached() && result.steps < MAX_STEPS_PER_RUN) {
    result.steps += 1;
    const s = await erasureRepo.erasureStep(d.id, ERASURE_BATCH);
    result.rows += s.rows;
    complete = s.complete;
  }
  if (!complete) return false;
  // False: a span arrived since the last step; the next run steps again.
  return erasureRepo.finishErasure(d.id);
}

/**
 * Second half of the end-user erasure: the requests past their grace period. The database lists
 * what is due and does each step itself (`ctxflow_erasure_due`, `_step`, `_finish`). A step
 * tombstones at most `ERASURE_BATCH` ledger rows (or deletes that many `span_text` or `span` rows),
 * so a big erasure takes many short transactions across runs. When a step reports nothing left,
 * `_finish` closes the request: status `done`, counts, the `purge_audit` row, no user data. Run by
 * `purge:sweep`, under the same deadline and budget logic.
 */
export async function sweepErasures(): Promise<ErasureSweepResult> {
  const result: ErasureSweepResult = {
    due: 0,
    steps: 0,
    rows: 0,
    finished: 0,
    failed: 0,
  };
  const due = await erasureRepo.listDue(DUE_LIMIT);
  result.due = due.length;
  for (const d of rotatedNow(due)) {
    try {
      if (await eraseOne(d, result)) result.finished += 1;
    } catch (error) {
      result.failed += 1;
      log.error(
        "erasure.sweep_failed",
        { tenantId: d.tenant_id, projectId: d.project_id },
        error,
      );
    }
    if (deadlineReached() || result.steps >= MAX_STEPS_PER_RUN) break;
  }
  return result;
}
