/**
 * The moves that close the conversation of a queue on screen (done, skip, release): what is typed is saved first,
 * nothing is left behind without asking, and a move that did not happen says what was saved.
 */
import { useMutation, useQuery } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import type { Drafts } from "@/composables/useAnnotationDrafts";
import type { Chat } from "@/composables/useChat";
import type { useKeptText } from "@/composables/useKeptText";
import type { useQueueConversation } from "@/composables/useQueueConversation";
import { useRereadScores } from "@/composables/useRereadScores";
import { useSession } from "@/composables/useSession";
import { errorMessage, errorStatus } from "@/lib/errors";
import { isNotHeld } from "@/lib/queues";
import { saveDraft } from "@/lib/save-draft";
import { isNoReply, NO_REPLY, timeLimit, within } from "@/lib/time-limit";
import { listScoreConfigsOptions } from "@/generated/api/@tanstack/vue-query.gen";
import {
  completeAnnotationQueueConversation,
  releaseAnnotationQueueConversation,
  skipAnnotationQueueConversation,
} from "@/generated/api/sdk.gen";

type Move = "done" | "skip" | "release";
const MOVES: Record<Move, typeof skipAnnotationQueueConversation> = {
  done: completeAnnotationQueueConversation,
  skip: skipAnnotationQueueConversation,
  release: releaseAnnotationQueueConversation,
};
const DISCARD: Record<Move, { title: string; text: string; label: string }> = {
  done: {
    title: "Finish this conversation?",
    text: "Some of what you wrote cannot be saved (a comment needs a value) and is lost.",
    label: "Finish",
  },
  skip: {
    title: "Skip this conversation?",
    text: "What you wrote and did not save is lost.",
    label: "Skip",
  },
  release: {
    title: "Release this conversation?",
    text: "What you wrote is not saved. It stays only while this page is open, if the conversation comes to you again.",
    label: "Release",
  },
};

const sentence = (text: string): string =>
  /[.!?]$/.test(text) ? text : `${text}.`;

/** The moves of the open conversation: their state, what the page says of them and the confirmation. */
export function useQueueMoves(page: {
  path: { projectId: string; environmentId: string; queueId: string };
  work: ReturnType<typeof useQueueConversation>;
  drafts: Drafts;
  chat: Chat;
  kept: ReturnType<typeof useKeptText>;
  /** The fields the queue asks on an answer. */
  fieldIds: () => readonly string[];
  /** The answers of the open conversation that this person can annotate. */
  answerable: () => readonly string[];
  /** Every target of the open conversation. */
  targets: () => readonly string[];
  canWork: () => boolean;
  /** Reads the queue again. */
  refetchQueue: () => Promise<unknown>;
  /** Reads the queue and its list again. */
  refresh: () => Promise<unknown>;
  /** A conversation is about to leave the screen. */
  closing: () => void;
}) {
  const { drafts, chat, kept } = page;
  const { wanted, conversation, held, lost, next, released, ended, readAgain } =
    page.work;

  const session = useSession();
  const notice = ref("");
  const moveFailure = ref("");
  watch(wanted, () => (moveFailure.value = ""));

  const configs = useQuery(
    listScoreConfigsOptions({ path: { projectId: page.path.projectId } }),
  );
  const reread = useRereadScores({
    projectId: page.path.projectId,
    environmentId: page.path.environmentId,
  });
  /**
   * Saves what is typed on the conversation and its answers, before it is closed. What was saved is told in
   * `saved`, one entry per answer or conversation, also when a later one fails.
   */
  async function saveAll(saved: string[]): Promise<void> {
    const all = configs.data.value ?? (await configs.refetch()).data ?? [];
    const noText = chat.head.value?.storeText === false;
    const asked = all.filter(
      (f) => f.archivedAt === null && (!noText || f.valueType !== "text"),
    );
    const open = [...page.answerable(), conversation.value?.conversationRef];
    try {
      for (const key of drafts.touched().filter((k) => open.includes(k))) {
        const ofConversation = key === conversation.value?.conversationRef;
        const draft = drafts.of(key);
        draft.failed = undefined;
        const done = await saveDraft({
          path: {
            projectId: page.path.projectId,
            environmentId: page.path.environmentId,
          },
          target: ofConversation ? { conversationRef: key } : { traceId: key },
          draft,
          fields: asked.filter((f) =>
            ofConversation
              ? f.appliesTo === "conversation" && f.annotatable
              : page.fieldIds().includes(f.id),
          ),
          author: session.value?.user.id ?? "",
          noText,
        }).catch((e: unknown) => {
          const noReply = isNoReply(e);
          draft.failed = {
            message: noReply ? NO_REPLY : errorMessage(e, "Could not save."),
            noReply,
          };
          throw e;
        });
        if (done.names.length > 0)
          saved.push(
            `${kept.nameOf(key).split(",")[0]}: ${done.names.join(", ")}`,
          );
        if (done.commentDropped)
          notice.value =
            "A comment was not kept: this project does not store text.";
      }
    } finally {
      // The forms show what the server now has.
      await reread();
    }
  }

  const nameOf = (key: string): string => kept.nameOf(key).split(",")[0] ?? "";

  /** What of these targets was not saved, and what got no reply. */
  function unsent(keys: readonly string[]): string {
    const noReply = keys.filter((k) => drafts.of(k).failed?.noReply === true);
    const refused = keys.filter((k) => !noReply.includes(k));
    return [
      refused.length > 0 ? `Not saved: ${refused.map(nameOf).join("; ")}.` : "",
      noReply.length > 0
        ? `No reply: ${noReply.map(nameOf).join("; ")} (it may or may not have been saved).`
        : "",
    ]
      .filter((part) => part !== "")
      .join(" ");
  }

  /** The targets of the open conversation that hold something typed and not saved. */
  const unsaved = (): string[] =>
    drafts.touched().filter((k) => page.targets().includes(k));

  /** What is true of each value after a move that did not happen. */
  function outcome(saved: readonly string[]): string {
    return [
      saved.length > 0 ? `Saved: ${saved.join("; ")}.` : "",
      unsent(unsaved()),
    ]
      .filter((part) => part !== "")
      .join(" ");
  }

  const move = useMutation({
    // Offline too it is sent, and ends: a paused request would block the page.
    networkMode: "always",
    mutationFn: async (input: { move: Move; conversationId: string }) => {
      await MOVES[input.move]({
        path: { ...page.path, conversationId: input.conversationId },
        signal: timeLimit(),
        throwOnError: true,
      });
    },
  });
  const saving = ref(false);
  const busy = computed(() => saving.value || move.isPending.value);
  const movable = computed(
    () => held.value && page.canWork() && !busy.value && !lost.value,
  );
  /** The move that waits for the person to accept losing what cannot be saved. */
  const asked = ref<{ move: Move; id: string } | null>(null);
  const askOpen = computed({
    get: () => asked.value !== null,
    set: (isOpen) => {
      if (!isOpen) asked.value = null;
    },
  });
  watch(wanted, () => (asked.value = null));
  async function apply(
    wantedMove: Move,
    id: string,
    saved: readonly string[] = [],
  ): Promise<void> {
    moveFailure.value = "";
    try {
      await move.mutateAsync({ move: wantedMove, conversationId: id });
    } catch (e) {
      if (conversation.value?.id !== id) return;
      if (isNotHeld(e)) lost.value = true;
      moveFailure.value = [
        isNoReply(e)
          ? NO_REPLY
          : `${sentence(errorMessage(e, "Could not do that."))} The conversation is not closed.`,
        outcome(saved),
      ].join(" ");
      // The queue can be archived or deleted by now: what the page says must follow.
      await within(page.refetchQueue());
      if (errorStatus(e) === 409 && page.canWork())
        await within(sayPending(id));
      return;
    }
    if (conversation.value?.id !== id) return void page.refresh();
    page.closing();
    // What the person accepted to lose is gone; a release keeps it for when it comes back.
    if (wantedMove !== "release") page.targets().forEach(drafts.discard);
    ended();
    notice.value = {
      done: "Done. Open it in the list to compare under All scores and history.",
      skip: "Skipped.",
      release: "Released. The conversation is free again.",
    }[wantedMove];
    if (wantedMove === "release") released();
    else await next();
    await page.refresh();
  }

  /** A move was refused: reads the conversation again and says which answers still wait. */
  async function sayPending(id: string): Promise<void> {
    const row = await readAgain(id);
    if (row === undefined || row.pending === 0) return;
    await reread();
    const waiting = row.turns
      .filter((t) => t.status === "pending")
      .map((t) => chat.turns.value.find((c) => c.traceId === t.traceId)?.seq);
    const which = waiting.every((seq) => seq !== undefined)
      ? ` (answer ${waiting.join(", ")})`
      : "";
    moveFailure.value = `${moveFailure.value} Still pending: ${row.pending} ${
      row.pending === 1 ? "answer" : "answers"
    }${which}. Reserve the conversation again to annotate what is new or was freed.`;
  }

  /** Done saves what is typed first; every move asks before it leaves something behind. */
  async function ask(wantedMove: Move): Promise<void> {
    const id = conversation.value?.id;
    if (id === undefined || !movable.value) return;
    notice.value = "";
    moveFailure.value = "";
    const saved: string[] = [];
    // With nothing to wait for or to save, the buttons stay as they are and keep the focus.
    saving.value = wantedMove === "done" || drafts.writing();
    try {
      // What is on its way can change what the move records: it is waited for.
      const failed = (await drafts.settled()).filter((key) =>
        page.targets().includes(key),
      );
      if (conversation.value?.id !== id) return;
      if (failed.length > 0) {
        moveFailure.value = `${unsent(failed)} The conversation is not closed.`;
        return;
      }
      if (wantedMove === "done") await saveAll(saved);
    } catch (e) {
      moveFailure.value = [
        `${sentence(isNoReply(e) ? NO_REPLY : errorMessage(e, "Could not save."))} The conversation is not closed.`,
        outcome(saved),
      ].join(" ");
      void page.refetchQueue();
      return;
    } finally {
      saving.value = false;
    }
    if (conversation.value?.id !== id) return;
    if (unsaved().length > 0) asked.value = { move: wantedMove, id };
    else await apply(wantedMove, id, saved);
  }
  function confirmMove(): void {
    const waiting = asked.value;
    asked.value = null;
    if (waiting === null || conversation.value?.id !== waiting.id) return;
    void apply(waiting.move, waiting.id);
  }

  return {
    notice,
    moveFailure,
    busy,
    movable,
    asked,
    askOpen,
    DISCARD,
    ask,
    confirmMove,
  };
}
