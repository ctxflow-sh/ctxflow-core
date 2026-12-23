/**
 * The like and dislike under an answer: one click saves it, says so and offers to undo it, which puts back
 * what was there before.
 */
import { reactive } from "vue";
import { useAnnotationDrafts } from "@/composables/useAnnotationDrafts";
import { useRereadScores } from "@/composables/useRereadScores";
import { byField } from "@/lib/annotation";
import { errorMessage } from "@/lib/errors";
import { createScore, deleteScore, listScores } from "@/generated/api/sdk.gen";

/** What the thumbs of one answer did last. */
export interface QuickLike {
  busy: boolean;
  /** Shown as pressed until the chat is read again. */
  value?: boolean | null;
  message: string;
  failed: boolean;
  undo?: () => Promise<void>;
}

/** `states` holds what the thumbs of each trace did last; `set` saves one. */
export function useQuickLike(
  path: { projectId: string; environmentId: string },
  author: () => string,
) {
  const reread = useRereadScores(path);
  const drafts = useAnnotationDrafts();
  const states = reactive(new Map<string, QuickLike>());

  /** Runs a write of one answer, one at a time, and says how it ended. */
  async function write(
    traceId: string,
    run: () => Promise<Partial<QuickLike>>,
    shown?: boolean,
  ): Promise<void> {
    if (states.get(traceId)?.busy) return;
    const before = states.get(traceId);
    states.set(traceId, {
      busy: true,
      message: "Saving…",
      failed: false,
      value: shown,
    });
    try {
      const done = await run();
      await reread();
      states.set(traceId, {
        busy: false,
        failed: false,
        message: "",
        ...done,
        value: undefined,
      });
    } catch (e) {
      states.set(traceId, {
        busy: false,
        failed: true,
        message: errorMessage(e, "Not saved."),
        undo: before?.undo,
      });
    }
  }

  async function set(
    traceId: string,
    fieldId: string,
    like: boolean,
  ): Promise<void> {
    await write(
      traceId,
      async () => {
        // Read now, so that undo puts back what is there and not what a page read earlier.
        const { data } = await listScores({
          path,
          query: { traceId, source: "human", author: author(), limit: 100 },
          throwOnError: true,
        });
        const previous = byField(data.items).get(fieldId);
        // The same thumb again takes back what this page just saved.
        const undo = states.get(traceId)?.undo;
        if (previous?.like === like)
          return { message: `Saved: ${like ? "like" : "dislike"}.`, undo };
        const draft = drafts.of(traceId);
        const comment = (
          draft.comments[fieldId] ??
          previous?.comment ??
          ""
        ).trim();
        const written = await createScore({
          path,
          body: {
            traceId,
            scores: [{ fieldId, like, ...(comment === "" ? {} : { comment }) }],
          },
          throwOnError: true,
        });
        Reflect.deleteProperty(draft.values, fieldId);
        Reflect.deleteProperty(draft.comments, fieldId);
        const scoreId = written.data.scores[0]?.id;
        return {
          message: `Saved: ${like ? "like" : "dislike"}.`,
          undo: () =>
            write(traceId, async () => {
              if (previous?.like != null)
                await createScore({
                  path,
                  body: {
                    traceId,
                    scores: [
                      {
                        fieldId,
                        like: previous.like,
                        ...(previous.comment
                          ? { comment: previous.comment }
                          : {}),
                      },
                    ],
                  },
                  throwOnError: true,
                });
              else if (scoreId !== undefined)
                await deleteScore({
                  path: { ...path, scoreId },
                  throwOnError: true,
                });
              return { message: "Undone." };
            }),
        };
      },
      like,
    );
  }

  return { states, set };
}
