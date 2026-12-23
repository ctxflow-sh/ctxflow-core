<script setup lang="ts">
/**
 * Work on one annotation queue (route `/evals/queues/:queueId`): the list of its conversations, the chat of the
 * one that is open and the annotation beside it. The scores of others can be consulted once the person finishes it.
 */
import { useInfiniteQuery, useMutation, useQuery } from "@tanstack/vue-query";
import { useEventListener, useTitle } from "@vueuse/core";
import { computed, ref, shallowRef, watch } from "vue";
import { RouterLink, useRoute } from "vue-router";
import ChatWorkspace from "@/components/chat/ChatWorkspace.vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import KeptText from "@/components/queues/KeptText.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Button } from "@/components/ui/button";
import { Kbd } from "@/components/ui/kbd";
import { Skeleton } from "@/components/ui/skeleton";
import { provideAnnotationDrafts } from "@/composables/useAnnotationDrafts";
import { useChat, type ChatSource } from "@/composables/useChat";
import { useKeptText } from "@/composables/useKeptText";
import { useLeaveWarning } from "@/composables/useLeaveWarning";
import { useRereadScores } from "@/composables/useRereadScores";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useOrgRole } from "@/composables/useOrgRole";
import { usePersonName } from "@/composables/usePersonName";
import { useQueueConversation } from "@/composables/useQueueConversation";
import { useSession } from "@/composables/useSession";
import { errorMessage, errorStatus } from "@/lib/errors";
import { isNotHeld, shortTrace } from "@/lib/queues";
import { saveDraft } from "@/lib/save-draft";
import { isNoReply, NO_REPLY, timeLimit, within } from "@/lib/time-limit";
import {
  listAnnotationQueueConversationsInfiniteQueryKey,
  listAnnotationQueuesOptions,
  listScoreConfigsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import {
  completeAnnotationQueueConversation,
  listAnnotationQueueConversations,
  releaseAnnotationQueueConversation,
  skipAnnotationQueueConversation,
} from "@/generated/api/sdk.gen";
import type {
  EvalsQueueBody as Queue,
  EvalsQueueConversationBody as Conversation,
  ConversationsOutputBody,
} from "@/generated/api/types.gen";

const env = useEnvironmentView();
const drafts = provideAnnotationDrafts();
const route = useRoute();
const queueId = String(route.params.queueId);
const path = {
  projectId: env.projectId,
  environmentId: env.environmentId,
  queueId,
};
const listPath = env.pathOf("evals/queues");
const session = useSession();
const userId = computed(() => session.value?.user.id ?? "");
const person = usePersonName();
const { can, role } = useOrgRole();
const canAnnotate = computed(() => can({ score: ["annotate"] }));

const queues = useQuery({
  ...listAnnotationQueuesOptions({
    path: { projectId: env.projectId, environmentId: env.environmentId },
    query: { includeArchived: true },
  }),
  refetchOnMount: "always",
});
const found = computed(() => queues.data.value?.find((q) => q.id === queueId));
/** The queue as last listed: what is in hand stays on screen with its form when the queue is deleted. */
const seen = shallowRef<Queue>();
watch(
  found,
  (now) => {
    if (now !== undefined) seen.value = now;
  },
  { immediate: true },
);
const deleted = computed(
  () =>
    queues.data.value !== undefined &&
    found.value === undefined &&
    seen.value !== undefined,
);

const list = useInfiniteQuery({
  queryKey: listAnnotationQueueConversationsInfiniteQueryKey({ path }),
  queryFn: async ({
    pageParam,
    signal,
  }: {
    pageParam: string | undefined;
    signal: AbortSignal;
  }) =>
    (
      await listAnnotationQueueConversations({
        path,
        query: {
          limit: 50,
          ...(pageParam === undefined ? {} : { cursor: pageParam }),
        },
        signal,
        throwOnError: true,
      })
    ).data,
  initialPageParam: undefined as string | undefined,
  getNextPageParam: (last: ConversationsOutputBody) =>
    last.nextCursor ?? undefined,
  refetchOnMount: "always",
});
const rows = computed(
  () => list.data.value?.pages.flatMap((p) => p.items) ?? [],
);
const progress = computed(() => list.data.value?.pages[0]);
/** A next page on its way is waited for: reading the list again would cancel it. */
async function refreshList(): Promise<void> {
  if (list.isFetchingNextPage.value)
    await list.fetchNextPage({ cancelRefetch: false });
  await list.refetch();
}
function refresh(): Promise<unknown> {
  return Promise.all([queues.refetch(), refreshList()]);
}

const queue = computed(() => found.value ?? seen.value);
// The server leaves out of a queue what cannot be asked: removed fields, and text fields when no text is stored.
const fieldIds = computed(() => queue.value?.fields.map((f) => f.id) ?? []);
const nothingToAsk = computed(() => queue.value?.fields.length === 0);
const canWork = computed(
  () =>
    canAnnotate.value &&
    !deleted.value &&
    queue.value?.archivedAt === null &&
    !nothingToAsk.value,
);

const {
  wanted,
  phase,
  conversation,
  held,
  failure,
  lost,
  open,
  next,
  released,
  ended,
  readAgain,
} = useQueueConversation({
  path,
  ready: () => role.value !== null && found.value !== undefined,
  canWork: () => canWork.value,
  changed: refresh,
});
useTitle(() => `${queue.value?.name ?? "Queue"} · ctxflow`);

const mine = computed(
  () =>
    conversation.value?.turns.filter((t) => t.completedBy === userId.value) ??
    [],
);
/** The answers this person can annotate: what they hold, and what they closed. */
const answerable = computed(() =>
  (conversation.value?.turns ?? [])
    .filter(
      (t) =>
        t.completedBy === userId.value ||
        (held.value && t.status === "pending"),
    )
    .map((t) => t.traceId),
);
const finished = computed(
  () => conversation.value?.pending === 0 && mine.value.length > 0,
);
const blind = computed(() => canAnnotate.value && !finished.value);
/**
 * What the chat of the open conversation reads: from the first answer to annotate, so that no page is read for
 * nothing. Decided once per conversation: a later change of what can be annotated moves nothing on screen.
 */
const source = shallowRef<{ id: string; from: ChatSource } | null>(null);
watch(
  conversation,
  (now) => {
    if (now === null) {
      source.value = null;
      return;
    }
    if (source.value?.id === now.id) return;
    const first = now.turns.find((t) => answerable.value.includes(t.traceId));
    let from: ChatSource = { traceId: now.id };
    if (first !== undefined) from = { traceId: first.traceId };
    else if (now.conversationRef !== null)
      from = { conversationRef: now.conversationRef };
    source.value = { id: now.id, from };
  },
  { immediate: true },
);
const chat = useChat(env.environmentId, () => source.value?.from ?? null);
/** Every target of the open conversation, whether or not it can be annotated now. */
const targets = computed(() => {
  const ref = conversation.value?.conversationRef;
  return [
    ...(conversation.value?.turns.map((t) => t.traceId) ?? []),
    ...(ref == null ? [] : [ref]),
  ];
});
const unsaved = (): boolean =>
  drafts.touched().some((key) => targets.value.includes(key));

const workspace = ref<InstanceType<typeof ChatWorkspace> | null>(null);
const notice = ref("");
const moveFailure = ref("");
watch(wanted, () => (moveFailure.value = ""));

const configs = useQuery(
  listScoreConfigsOptions({ path: { projectId: env.projectId } }),
);
const reread = useRereadScores({
  projectId: env.projectId,
  environmentId: env.environmentId,
});
const kept = useKeptText({
  projectId: env.projectId,
  drafts,
  chat,
  current: () => targets.value,
  inForm: () => {
    const now = conversation.value;
    if (now === null || deleted.value) return [];
    const ref = now.conversationRef;
    return [
      ...answerable.value,
      ...(ref !== null && (held.value || mine.value.length > 0) ? [ref] : []),
    ];
  },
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
  const open = [...answerable.value, conversation.value?.conversationRef];
  try {
    for (const key of drafts.touched().filter((k) => open.includes(k))) {
      const ofConversation = key === conversation.value?.conversationRef;
      const draft = drafts.of(key);
      draft.failed = undefined;
      const done = await saveDraft({
        path: { projectId: env.projectId, environmentId: env.environmentId },
        target: ofConversation ? { conversationRef: key } : { traceId: key },
        draft,
        fields: asked.filter((f) =>
          ofConversation
            ? f.appliesTo === "conversation" && f.annotatable
            : fieldIds.value.includes(f.id),
        ),
        author: userId.value,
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

const sentence = (text: string): string =>
  /[.!?]$/.test(text) ? text : `${text}.`;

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

/** What is true of each value after a move that did not happen. */
function outcome(saved: readonly string[]): string {
  const left = drafts.touched().filter((k) => targets.value.includes(k));
  return [saved.length > 0 ? `Saved: ${saved.join("; ")}.` : "", unsent(left)]
    .filter((part) => part !== "")
    .join(" ");
}

type Move = "done" | "skip" | "release";
const MOVES: Record<Move, typeof skipAnnotationQueueConversation> = {
  done: completeAnnotationQueueConversation,
  skip: skipAnnotationQueueConversation,
  release: releaseAnnotationQueueConversation,
};
const move = useMutation({
  // Offline too it is sent, and ends: a paused request would block the page.
  networkMode: "always",
  mutationFn: async (input: { move: Move; conversationId: string }) => {
    await MOVES[input.move]({
      path: { ...path, conversationId: input.conversationId },
      signal: timeLimit(),
      throwOnError: true,
    });
  },
});
const saving = ref(false);
const busy = computed(() => saving.value || move.isPending.value);
const movable = computed(
  () => held.value && canWork.value && !busy.value && !lost.value,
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
    await within(queues.refetch());
    if (errorStatus(e) === 409 && canWork.value) await within(sayPending(id));
    return;
  }
  if (conversation.value?.id !== id) return void refresh();
  arriving = true;
  // What the person accepted to lose is gone; a release keeps it for when it comes back.
  if (wantedMove !== "release") targets.value.forEach(drafts.discard);
  ended();
  notice.value = {
    done: "Done. Open it in the list to compare under All scores and history.",
    skip: "Skipped.",
    release: "Released. The conversation is free again.",
  }[wantedMove];
  if (wantedMove === "release") released();
  else await next();
  await refresh();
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

/** The area of the conversation: after a move the focus goes there, as the button that had it is gone. */
const stage = ref<HTMLElement | null>(null);
let arriving = false;
watch(
  [phase, () => conversation.value?.id],
  () => {
    if (!arriving || phase.value === "loading") return;
    arriving = false;
    stage.value?.focus({ preventScroll: true });
  },
  { flush: "post" },
);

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
      targets.value.includes(key),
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
    void queues.refetch();
    return;
  } finally {
    saving.value = false;
  }
  if (conversation.value?.id !== id) return;
  if (unsaved()) asked.value = { move: wantedMove, id };
  else await apply(wantedMove, id, saved);
}
function confirmMove(): void {
  const waiting = asked.value;
  asked.value = null;
  if (waiting === null || conversation.value?.id !== waiting.id) return;
  void apply(waiting.move, waiting.id);
}

/** After the reservation ran out: takes the same conversation again, keeping what was written. */
async function reserveAgain(): Promise<void> {
  const id = conversation.value?.id;
  if (id === undefined) return;
  moveFailure.value = "";
  await open(id);
  if (conversation.value?.id === id && !held.value && !finished.value)
    moveFailure.value =
      "This conversation cannot be reserved again: someone else has it or it is closed.";
}

/** Why nothing can be saved now. */
const blocked = computed(() => {
  if (deleted.value)
    return "This queue was deleted: nothing can be saved in it.";
  if (queue.value?.archivedAt !== null)
    return "This queue is archived: nothing can be saved in it.";
  if (lost.value)
    return "Your reservation ran out: reserve the conversation again to save.";
  if (busy.value) return "Wait: the conversation is being closed.";
  return undefined;
});

/** What a row of the list says of its conversation. */
function stateOf(row: Conversation): string {
  if (row.id === conversation.value?.id && held.value)
    return "You are on this one";
  if (row.heldBy !== null) return `Reserved by ${person(row.heldBy)}`;
  if (row.pending > 0) return "Pending";
  const byMe = row.turns.some((t) => t.completedBy === userId.value);
  const word = row.done > 0 ? "Done" : "Skipped";
  return byMe ? `${word} by you` : word;
}
const title = (row: Conversation): string =>
  row.question ?? `Turn ${shortTrace(row.turns[0]?.traceId ?? row.id)}`;
const announcement = computed(() =>
  conversation.value === null
    ? ""
    : `Conversation "${title(conversation.value)}" is open.`,
);
const emptyText = computed(() => {
  const counts = queue.value?.counts;
  if (counts === undefined) return "";
  if (counts.pending + counts.done + counts.skipped === 0)
    return 'This queue is empty. Add turns with "Send to queue" from a conversation or Traces.';
  if (counts.pending === 0) return "All done: no turn is left to review.";
  return "No conversation can be taken: they are reserved or assigned to other people, or their spans are no longer stored.";
});

useLeaveWarning(
  () => drafts.touched().length > 0,
  () => drafts.writing(),
);

/** An open dialog, menu or list takes the keys for itself. */
const OVERLAYS =
  '[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"]';
/** Controls that type or search with letters. */
const LETTER_CONTROLS =
  'textarea, input:not([type="range"]):not([type="checkbox"]), select, [contenteditable="true"], [role="combobox"]';
/** Like or dislike of the field that has the focus, else of the selected answer. */
function rate(value: boolean): void {
  const focused = document.activeElement
    ?.closest('[data-testid="annotation-field"]')
    ?.querySelector<HTMLElement>(
      `[data-testid="annotation-${value ? "like" : "dislike"}"]`,
    );
  if (workspace.value?.refuses()) return;
  if (focused) focused.click();
  else workspace.value?.like(value);
}
const LETTERS: Record<string, () => void> = {
  s: () => void ask("skip"),
  r: () => void ask("release"),
  "1": () => rate(true),
  "2": () => rate(false),
};
useEventListener(window, "keydown", (event: KeyboardEvent) => {
  const target = event.target;
  if (event.defaultPrevented || event.repeat || event.altKey) return;
  if (!(target instanceof HTMLElement) || conversation.value === null) return;
  // A click on plain text leaves the focus on the body or on the main of the shell.
  const inPage =
    target.matches("body, main") ||
    target.closest('[data-testid="queue-workspace"]') !== null;
  if (!inPage || document.querySelector(OVERLAYS) !== null) return;
  if (event.ctrlKey || event.metaKey) {
    if (event.key !== "Enter") return;
    event.preventDefault();
    workspace.value?.save();
    return;
  }
  if (target.closest(LETTER_CONTROLS)) return;
  if (event.key === "Enter") {
    // A focused button or link keeps its own Enter.
    if (target.closest("button, a, summary")) return;
    event.preventDefault();
    workspace.value?.save();
  } else LETTERS[event.key]?.();
});
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage workspace data-testid="queue-workspace">
      <ViewHeader :title="queue?.name ?? 'Queue'" />
      <div
        class="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 border-b border-border px-4 py-2 text-sm"
      >
        <RouterLink
          :to="listPath"
          class="rounded-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
          data-testid="queue-back"
          >Evals / Queues</RouterLink
        >
        <span
          v-if="progress"
          class="text-muted-foreground tabular-nums"
          data-testid="queue-progress"
          >{{ progress.done }} of {{ progress.total }} conversations done</span
        >
      </div>
      <ViewError
        v-if="queues.isError.value && !queues.data.value"
        class="m-4"
        what="the queue"
        @retry="void queues.refetch()"
      />
      <div
        v-else-if="!queues.data.value"
        class="flex flex-col gap-2 p-4"
        aria-busy="true"
      >
        <Skeleton class="h-8 w-1/3" />
        <Skeleton class="h-40 w-full" />
      </div>
      <p v-else-if="!queue" class="p-4 text-sm" data-testid="queue-not-found">
        This queue does not exist in this environment.
      </p>
      <template v-else>
        <p
          v-if="deleted"
          role="alert"
          class="border-b border-border px-4 py-2 text-sm text-destructive"
          data-testid="queue-notice-deleted"
        >
          This queue was deleted. Nothing more can be saved in it. What you
          wrote stays here until you leave this page.
        </p>
        <p
          v-else-if="queue.archivedAt !== null"
          class="border-b border-border px-4 py-2 text-sm text-warning"
          data-testid="queue-notice-archived"
        >
          This queue is archived: it can be read, not worked.
        </p>
        <p
          v-else-if="role !== null && !canAnnotate"
          class="border-b border-border px-4 py-2 text-sm text-muted-foreground"
          data-testid="queue-notice-viewer"
        >
          Your role can read the queue, not annotate.
        </p>
        <KeptText
          v-if="kept.text.value"
          :text="kept.text.value"
          :left="kept.left.value"
        />
        <p
          v-if="nothingToAsk"
          class="border-b border-border px-4 py-2 text-sm text-warning"
          data-testid="queue-notice-nothing-to-ask"
        >
          This queue has nothing to ask: its fields were removed from the
          project, or they are text fields and the project does not store text.
        </p>
        <p role="status" class="sr-only" data-testid="queue-announce">
          {{ announcement }}
        </p>
        <p
          role="status"
          :class="
            notice
              ? 'border-b border-border px-4 py-2 text-sm text-success'
              : 'sr-only'
          "
          data-testid="queue-notice"
        >
          {{ notice }}
        </p>
        <p
          v-if="moveFailure || (phase === 'open' && failure)"
          role="alert"
          class="border-b border-border px-4 py-2 text-sm text-destructive"
          data-testid="queue-error"
        >
          {{ moveFailure || failure }}
        </p>
        <div
          class="flex min-w-0 flex-1 flex-col lg:grid lg:min-h-0 lg:grid-cols-[14rem_minmax(0,1fr)] lg:grid-rows-[minmax(0,1fr)]"
        >
          <nav
            class="max-h-44 min-w-0 shrink-0 overflow-y-auto border-b border-border lg:max-h-none lg:border-r lg:border-b-0"
            aria-label="Conversations of the queue"
          >
            <ViewError
              v-if="list.isError.value && !deleted"
              class="m-3"
              what="the conversations"
              @retry="void list.refetch()"
            />
            <ul data-testid="queue-items">
              <li v-for="row in rows" :key="row.id">
                <RouterLink
                  :to="{ query: { ...route.query, conversation: row.id } }"
                  :class="[
                    'block border-b border-border px-3.5 py-2 text-[13px] outline-none hover:bg-accent/60 focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:ring-inset',
                    row.id === wanted && 'bg-accent',
                  ]"
                  :aria-current="row.id === wanted ? 'true' : undefined"
                  data-testid="queue-item"
                >
                  <span class="block truncate font-medium">{{
                    title(row)
                  }}</span>
                  <span class="text-muted-foreground">{{ stateOf(row) }}</span>
                </RouterLink>
              </li>
            </ul>
            <Button
              v-if="list.hasNextPage.value"
              variant="outline"
              size="sm"
              class="m-3"
              :disabled="list.isFetching.value"
              data-testid="queue-items-more"
              @click="void list.fetchNextPage()"
              >Load more</Button
            >
            <p
              v-if="list.isFetchNextPageError.value"
              role="alert"
              class="px-3.5 pb-3 text-sm text-destructive"
              data-testid="queue-items-more-failed"
            >
              Could not load more. Try again.
            </p>
          </nav>

          <div
            v-if="phase === 'open' && conversation"
            ref="stage"
            tabindex="-1"
            class="flex min-w-0 flex-col outline-none focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:ring-inset lg:min-h-0"
            :data-conversation="conversation.id"
            data-testid="queue-conversation"
          >
            <ChatWorkspace
              :key="conversation.id"
              ref="workspace"
              :project-id="env.projectId"
              :environment-id="env.environmentId"
              :chat="chat"
              :answerable="answerable"
              :conversation-open="held || mine.length > 0"
              :field-ids="fieldIds"
              :blocked="blocked"
              :blind="blind"
              :has="env.has"
              new-tab
              :after-last="
                held && canWork
                  ? 'This is the last answer. Use “Done, next conversation” when you finish.'
                  : undefined
              "
            >
              <template #footer>
                <div
                  class="sticky bottom-0 flex flex-col gap-2 border-t border-border bg-background px-4 py-3 text-sm"
                  data-testid="queue-actions"
                >
                  <div
                    v-if="lost && canWork"
                    role="alert"
                    class="flex flex-wrap items-center gap-2 text-warning"
                    data-testid="queue-notice-lost"
                  >
                    <span
                      >Your reservation ran out or was lost. What you wrote
                      stays here and is not saved.</span
                    >
                    <Button
                      size="sm"
                      data-testid="queue-reserve-again"
                      @click="reserveAgain"
                      >Reserve it again</Button
                    >
                    <Button
                      size="sm"
                      variant="outline"
                      data-testid="queue-next"
                      @click="next()"
                      >Next conversation</Button
                    >
                  </div>
                  <div
                    v-else-if="held && canWork"
                    class="flex flex-wrap items-center gap-2"
                  >
                    <Button
                      :disabled="!movable"
                      data-testid="queue-done"
                      @click="ask('done')"
                      >Done, next conversation</Button
                    >
                    <Button
                      variant="outline"
                      :disabled="!movable"
                      data-testid="queue-skip"
                      @click="ask('skip')"
                      >Skip</Button
                    >
                    <Button
                      variant="ghost"
                      :disabled="!movable"
                      data-testid="queue-release"
                      @click="ask('release')"
                      >Release</Button
                    >
                    <span class="text-xs text-muted-foreground"
                      >Done saves what you marked. Skip closes it with no score;
                      Release gives it back.</span
                    >
                  </div>
                  <div v-else class="flex flex-wrap items-center gap-2">
                    <span
                      class="text-muted-foreground"
                      data-testid="queue-read-only"
                    >
                      <template v-if="conversation.heldBy !== null"
                        >{{ person(conversation.heldBy) }} is on this
                        conversation: read only.</template
                      >
                      <template v-else-if="finished"
                        >You finished this one. You can still correct your
                        values.</template
                      >
                      <template v-else>Read only.</template>
                    </span>
                    <Button
                      v-if="canWork"
                      size="sm"
                      variant="outline"
                      data-testid="queue-next"
                      @click="next()"
                      >Next conversation</Button
                    >
                  </div>
                  <ul
                    v-if="held"
                    class="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground max-lg:hidden"
                    aria-label="Keys"
                    data-testid="queue-keys"
                  >
                    <li><Kbd>1</Kbd> like, <Kbd>2</Kbd> dislike</li>
                    <li>
                      <Kbd>Enter</Kbd> next answer, saving what is pending (<Kbd
                        >Ctrl</Kbd
                      >
                      <Kbd>Enter</Kbd> from a text box)
                    </li>
                    <li><Kbd>s</Kbd> skip, <Kbd>r</Kbd> release</li>
                  </ul>
                </div>
              </template>
            </ChatWorkspace>
          </div>
          <div
            v-else
            ref="stage"
            tabindex="-1"
            class="flex flex-col items-start gap-3 p-4 text-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:ring-inset"
          >
            <Skeleton
              v-if="phase === 'loading' && role !== null && !deleted"
              class="h-24 w-full"
            />
            <template v-else-if="phase === 'released'">
              <p>
                The next conversation can be the one you released. To pass over
                it, skip it.
              </p>
              <Button data-testid="queue-next" @click="next()"
                >Take the next conversation</Button
              >
            </template>
            <template v-else>
              <p v-if="phase === 'none'" data-testid="queue-empty">
                {{ emptyText }}
              </p>
              <p
                v-else-if="phase === 'missing'"
                data-testid="queue-conversation-missing"
              >
                This conversation is not in this queue.
              </p>
              <p v-else-if="phase === 'failed'" role="alert">{{ failure }}</p>
              <Button
                variant="outline"
                data-testid="queue-next"
                @click="next()"
                >{{ phase === "failed" ? "Try again" : "Check again" }}</Button
              >
            </template>
          </div>
        </div>
      </template>
      <ConfirmDialog
        v-model:open="askOpen"
        :title="DISCARD[asked?.move ?? 'skip'].title"
        :description="DISCARD[asked?.move ?? 'skip'].text"
        :confirm-label="DISCARD[asked?.move ?? 'skip'].label"
        testid="queue-discard"
        @confirm="confirmMove"
      />
    </EdgePage>
  </EnvironmentBoundary>
</template>
