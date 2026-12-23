/**
 * The like and dislike under an answer: one click saves it, says so and offers to undo it, which puts back
 * what was there before. Undo acts only while the score of that click is still the current one.
 */
import { reactive } from "vue";
import { useAnnotationDrafts } from "@/composables/useAnnotationDrafts";
import { useRereadScores } from "@/composables/useRereadScores";
import { byField } from "@/lib/annotation";
import { errorMessage } from "@/lib/errors";
import { isNoReply, NO_REPLY, timeLimit } from "@/lib/time-limit";
import { createScore, deleteScore, listScores } from "@/generated/api/sdk.gen";

/** What the thumbs of one answer did last. */
export interface QuickLike {
  busy: boolean;
  /** Shown as pressed until the chat is read again. */
  value?: boolean | null;
  message: string;
  failed: boolean;
  /** The score the last click made: what `undo` takes back. */
  scoreId?: string;
  undo?: () => Promise<void>;
}

const saved = (like: boolean): string => `Saved: ${like ? "like" : "dislike"}.`;

/** `states` holds what the thumbs of each trace did last; `set` saves one. */
export function useQuickLike(
  path: { projectId: string; environmentId: string },
  author: () => string,
  /** Something can be undone now. */
  allowed: () => boolean,
) {
  const reread = useRereadScores(path);
  const drafts = useAnnotationDrafts();
  const states = reactive(new Map<string, QuickLike>());
  /** The last choice made while a write of the same answer was on its way. */
  const waiting = new Map<string, () => Promise<void>>();

  /** The score of a field as the server has it now. */
  async function current(
    traceId: string,
    fieldId: string,
    signal: AbortSignal,
  ) {
    const { data } = await listScores({
      signal,
      path,
      query: { traceId, source: "human", author: author(), limit: 100 },
      throwOnError: true,
    });
    return byField(data.items).get(fieldId);
  }

  /** Runs a write of one answer, one at a time, says how it ended and sends what was chosen meanwhile. */
  async function write(
    traceId: string,
    run: (before: QuickLike | undefined) => Promise<Partial<QuickLike>>,
    shown?: boolean,
  ): Promise<void> {
    if (states.get(traceId)?.busy) return;
    const before = states.get(traceId);
    drafts.of(traceId).failed = undefined;
    states.set(traceId, {
      busy: true,
      message: "Saving…",
      failed: false,
      value: shown,
    });
    await drafts.track(
      traceId,
      (async () => {
        let ok = true;
        try {
          const done = await run(before);
          await reread();
          states.set(traceId, {
            busy: false,
            failed: false,
            message: "",
            ...done,
            value: undefined,
          });
        } catch (e) {
          const noReply = isNoReply(e);
          const message = noReply ? NO_REPLY : errorMessage(e, "Not saved.");
          states.set(traceId, {
            busy: false,
            failed: true,
            message,
            scoreId: before?.scoreId,
            undo: before?.undo,
          });
          // A choice made meanwhile takes the place of the one that failed.
          ok = waiting.has(traceId);
          if (!ok) drafts.of(traceId).failed = { message, noReply };
        }
        const then = waiting.get(traceId);
        waiting.delete(traceId);
        await then?.();
        return ok;
      })(),
    );
  }

  /** Puts back what was there before the click that made `scoreId`. */
  function undoOf(
    traceId: string,
    fieldId: string,
    scoreId: string,
    previous: { like: boolean | null; comment: string | null } | undefined,
  ): () => Promise<void> {
    return () =>
      write(traceId, async () => {
        if (!allowed())
          return { message: "Nothing can be saved now.", failed: true };
        const signal = timeLimit();
        if ((await current(traceId, fieldId, signal))?.id !== scoreId)
          return {
            message:
              "This rating was changed after your click: nothing was undone.",
            failed: true,
          };
        if (previous?.like == null)
          await deleteScore({
            path: { ...path, scoreId },
            signal,
            throwOnError: true,
          });
        else {
          const { like, comment } = previous;
          await createScore({
            path,
            body: {
              traceId,
              scores: [{ fieldId, like, ...(comment ? { comment } : {}) }],
            },
            signal,
            throwOnError: true,
          });
        }
        return { message: "Undone." };
      });
  }

  /** A choice that was not saved waits in the draft of its answer, unless a later one is on its way. */
  function keep(traceId: string, fieldId: string, like: boolean): void {
    if (waiting.has(traceId)) return;
    const draft = drafts.of(traceId);
    draft.values[fieldId] = like;
    draft.dirty = undefined;
  }

  /** Writes a thumb, and says what can be undone. */
  async function rate(
    traceId: string,
    fieldId: string,
    like: boolean,
    before: QuickLike | undefined,
  ): Promise<Partial<QuickLike>> {
    // Read now, so that undo puts back what is there and not what a page read earlier.
    const signal = timeLimit();
    const previous = await current(traceId, fieldId, signal);
    // The same thumb again changes nothing: what could be undone still can.
    if (previous?.like === like) {
      // Also a choice that was sent before and got no reply.
      Reflect.deleteProperty(drafts.of(traceId).values, fieldId);
      return {
        message: saved(like),
        scoreId: before?.scoreId,
        undo: before?.undo,
      };
    }
    const draft = drafts.of(traceId);
    const comment = (draft.comments[fieldId] ?? previous?.comment ?? "").trim();
    const written = await createScore({
      path,
      body: {
        traceId,
        scores: [{ fieldId, like, ...(comment === "" ? {} : { comment }) }],
      },
      signal,
      throwOnError: true,
    });
    Reflect.deleteProperty(draft.values, fieldId);
    Reflect.deleteProperty(draft.comments, fieldId);
    const scoreId = written.data.scores[0]?.id;
    if (scoreId === undefined) return { message: saved(like) };
    return {
      message: saved(like),
      scoreId,
      undo: undoOf(traceId, fieldId, scoreId, previous),
    };
  }

  async function set(
    traceId: string,
    fieldId: string,
    like: boolean,
  ): Promise<void> {
    const now = states.get(traceId);
    if (now?.busy) {
      waiting.set(traceId, () => set(traceId, fieldId, like));
      states.set(traceId, { ...now, value: like });
      return;
    }
    await write(
      traceId,
      async (before) => {
        // A click that was accepted is sent, also when the page blocks new ones meanwhile.
        try {
          return await rate(traceId, fieldId, like, before);
        } catch (e) {
          keep(traceId, fieldId, like);
          throw e;
        }
      },
      like,
    );
  }

  return { states, set };
}
