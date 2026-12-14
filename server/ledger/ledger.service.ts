/**
 * Evidence ledger use cases: append a batch to a chain and verify a chain. The pure rules are in
 * `ledger.rules.ts`, the SQL in `ledger.repo.ts`.
 */
import { withTenant } from "../utils/tenant";
import * as ledgerRepo from "./ledger.repo";
import type { AppendHook, AppendInfo } from "./ledger.repo";
import {
  chainRows,
  endUserRows,
  initialVerifyState,
  prepare,
  verifyRow,
  type ChainVerification,
  type LedgerBatch,
  type LedgerContext,
} from "./ledger.rules";

/** Run append hooks in order within the same transaction. */
export function composeAppendHooks(
  ...hooks: (AppendHook | undefined)[]
): AppendHook {
  return async (tx, seqs, info: AppendInfo) => {
    for (const hook of hooks) if (hook) await hook(tx, seqs, info);
  };
}

/**
 * Appends a batch to the chain in one transaction: the resource and scope events that the chain
 * does not hold yet (looked up by content hash), then the spans. Serialization and hashing of
 * payloads happen before the chain lock; under the lock only seq, time and the chain hash are
 * added. Resources and scopes are reused only within the UTC day of `receivedAt` (day epoch): the
 * resource and scope events of a span are always in the same UTC day as the span. `onAppend` runs last, in the same transaction. Returns the number of events appended
 * and the new head seq. A failed call appends nothing.
 */
export function appendSpans(
  ctx: LedgerContext,
  batch: LedgerBatch,
  onAppend?: AppendHook,
): Promise<{ appended: number; headSeq: number }> {
  const prepared = prepare(batch);
  return withTenant(
    ctx,
    async (uow) => {
      const head = await ledgerRepo.lockHead(uow, ctx);
      // Read after the lock is taken. The head row is locked `FOR UPDATE` until commit and every
      // append of the chain (the insert of its events and the bump of the head) runs under it,
      // so no other append adds events between `knownContent` and the insert, and `receivedAt`
      // follows the order of the chain (up to the clock differences of the app processes). That
      // is what makes the day epoch of the content sound.
      const receivedAt = new Date();
      const known = await ledgerRepo.knownContent(uow, ctx, receivedAt, [
        ...prepared.resources,
        ...prepared.scopes,
      ]);
      const events = [
        ...prepared.resources.filter((e) => !known.has(e.contentHash)),
        ...prepared.scopes.filter((e) => !known.has(e.contentHash)),
        ...prepared.spans,
      ];
      const { rows, seq, hash } = chainRows(ctx, events, head, receivedAt);
      await ledgerRepo.insertEvents(uow, rows);
      if (rows.length > 0) {
        await ledgerRepo.updateHead(uow, ctx, seq, hash);
      }
      // Same transaction and under the head lock, so the month counter never drifts from the chain.
      if (prepared.spans.length > 0) {
        await ledgerRepo.countSpansIn(
          uow,
          ctx,
          receivedAt,
          prepared.spans.length,
        );
      }
      // Spans are the last events of the batch, in batch order.
      const first = seq - prepared.spans.length + 1;
      // The trace lookup of the end users named in the spans, in the same transaction;
      // a trigger adds the trace to a pending erasure of the user. Before the hooks, which read it.
      await ledgerRepo.insertEndUserTraces(
        uow,
        endUserRows(ctx, prepared.spans, first),
      );
      if (onAppend !== undefined) {
        await ledgerRepo.runHook(
          uow,
          onAppend,
          prepared.spans.map((_, i) => first + i),
          { previousHeadSeq: head.seq, headSeq: seq },
        );
      }
      return { appended: rows.length, headSeq: seq };
    },
    { projectId: ctx.projectId },
  );
}

/**
 * Recomputes the whole chain and compares it with what is stored, in one consistent snapshot
 * (so concurrent appends never show as a mismatch): gapless `seq` from 1 (from the floor when a
 * retention cut stored one: the `prev_hash` of the first remaining row must be the floor `hash`),
 * `prev_hash` links,
 * every `hash` over the envelope (so `kind` and `received_at` are bound), the columns derived
 * from the payload (`trace_id`, `span_id`, `event_time`, `content_hash`), that every span
 * references a resource and a scope stored earlier (and still stored), and the chain head.
 * Read-only.
 *
 * @public Integrity verifier of the ledger API (`GET /api/environments/:environmentId/chain/verify`).
 */
export function verifyChain(ctx: LedgerContext): Promise<ChainVerification> {
  return withTenant(
    ctx,
    async (uow): Promise<ChainVerification> => {
      const floor = await ledgerRepo.readFloor(uow, ctx);
      const state = initialVerifyState(floor);
      for (;;) {
        const page = await ledgerRepo.readPage(uow, ctx, state.expectedSeq - 1);
        if (page.length === 0) break;
        for (const row of page) {
          const failure = verifyRow(ctx, row, state);
          if (failure !== null) return failure;
        }
      }
      const head = await ledgerRepo.readHead(uow, ctx);
      const length = state.expectedSeq - 1;
      if (
        (head?.seq ?? 0) !== length ||
        (head?.hash ?? null) !== state.prevHash
      ) {
        return { ok: false, seq: length, reason: "chain head mismatch" };
      }
      return {
        ok: true,
        length,
        headHash: state.prevHash,
        floor: floor?.seq ?? null,
      };
    },
    { projectId: ctx.projectId, snapshot: true },
  );
}
