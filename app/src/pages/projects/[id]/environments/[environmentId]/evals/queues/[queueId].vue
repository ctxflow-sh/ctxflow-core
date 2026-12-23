<script setup lang="ts">
/**
 * Work on one annotation queue (route `/evals/queues/:queueId`): the list of its turns, the turn a person holds
 * and the form with the fields of the queue. Nothing here reads a score of anybody else before the turn is done.
 */
import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/vue-query";
import { useEventListener, useTitle } from "@vueuse/core";
import { computed, nextTick, reactive, ref, shallowRef, watch } from "vue";
import { onBeforeRouteLeave, RouterLink, useRoute } from "vue-router";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import PreviousScores from "@/components/queues/PreviousScores.vue";
import QueueTurn from "@/components/queues/QueueTurn.vue";
import AnnotationForm from "@/components/scores/AnnotationForm.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Button } from "@/components/ui/button";
import { Kbd } from "@/components/ui/kbd";
import { Skeleton } from "@/components/ui/skeleton";
import { provideAnnotationDrafts } from "@/composables/useAnnotationDrafts";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useOrgRole } from "@/composables/useOrgRole";
import { useReservation } from "@/composables/useReservation";
import { useSession } from "@/composables/useSession";
import { errorMessage, errorStatus } from "@/lib/errors";
import { isNotHeld, shortTrace } from "@/lib/queues";
import { traceTo } from "@/lib/trace-links";
import {
  listAnnotationQueueItemsInfiniteQueryKey,
  listAnnotationQueuesOptions,
  releaseAnnotationQueueItemMutation,
  skipAnnotationQueueItemMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import {
  completeAnnotationQueueItem,
  createScore,
  listAnnotationQueueItems,
  releaseAnnotationQueueItem,
  renewAnnotationQueueItem,
  takeNextAnnotationQueueItem,
} from "@/generated/api/sdk.gen";
import type {
  EvalsNewScore,
  EvalsQueueBody as Queue,
  EvalsQueueItemBody as Item,
  ItemsOutputBody,
} from "@/generated/api/types.gen";

const env = useEnvironmentView();
provideAnnotationDrafts();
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
const { can, role } = useOrgRole();
const canAnnotate = computed(() => can({ score: ["annotate"] }));

const queues = useQuery({
  ...listAnnotationQueuesOptions({
    path: {
      projectId: env.projectId,
      environmentId: env.environmentId,
    },
    query: { includeArchived: true },
  }),
  refetchOnMount: "always",
});
const found = computed(() => queues.data.value?.find((q) => q.id === queueId));
/** The queue as last listed: a turn in hand stays on screen with its form when the queue is deleted. */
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
const queue = computed(
  () => found.value ?? (item.value === null ? undefined : seen.value),
);
useTitle(() => `${queue.value?.name ?? "Queue"} · ctxflow`);
// The server leaves out of a queue what cannot be asked: removed fields, and text fields when no text is stored.
const fieldIds = computed(() => queue.value?.fields.map((f) => f.id) ?? []);

const items = useInfiniteQuery({
  queryKey: listAnnotationQueueItemsInfiniteQueryKey({ path }),
  queryFn: async ({
    pageParam,
    signal,
  }: {
    pageParam: string | undefined;
    signal: AbortSignal;
  }) =>
    (
      await listAnnotationQueueItems({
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
  getNextPageParam: (last: ItemsOutputBody) => last.nextCursor ?? undefined,
  refetchOnMount: "always",
});
const rows = computed(
  () => items.data.value?.pages.flatMap((p) => p.items) ?? [],
);
const queryClient = useQueryClient();
async function reread(): Promise<void> {
  await Promise.all([queues.refetch(), items.refetch()]);
  await queryClient.invalidateQueries({
    queryKey: listAnnotationQueueItemsInfiniteQueryKey({ path }),
    refetchType: "none",
  });
}

/** `idle` before the first turn; `released` after giving one back; `none` when there is no turn for this person. */
type Phase = "idle" | "taking" | "working" | "released" | "none" | "failed";
const phase = ref<Phase>("idle");
/** The turn on screen, once its text is read. */
const shown = ref<{ traceId: string; ref: string; question: string } | null>(
  null,
);
/** Said to a screen reader when another turn is there. */
const announcement = ref("");
const item = ref<Item | null>(null);
const failure = ref("");
const notice = ref("");
/** The turn saved last, to show how others scored it. */
const previous = ref<{ traceId: string; name: string } | null>(null);
/** Items this page completed: a further save of one goes to the scores alone. */
const completed = reactive(new Set<string>());
const alreadyDone = ref(false);
/** The server dropped a comment in the save under way. */
let commentDropped = false;

const reservation = useReservation((itemId) =>
  renewAnnotationQueueItem({
    path: { ...path, itemId },
    throwOnError: true,
  }),
);
const lost = reservation.lost;

const form = ref<InstanceType<typeof AnnotationForm> | null>(null);
const unsavedCount = computed(() => form.value?.unsavedCount ?? 0);
const panel = ref<HTMLElement | null>(null);
/** The keys work from the panel of the turn: it takes the focus with every new turn. */
async function focusPanel(): Promise<void> {
  await nextTick();
  // A new turn starts at the top: of the page on a phone, of each column on a desktop.
  window.scrollTo(0, 0);
  panel.value?.scrollTo(0, 0);
  panel.value?.focus({ preventScroll: true });
}

async function claim(): Promise<Item | null> {
  const { data } = await takeNextAnnotationQueueItem({
    path,
    throwOnError: true,
  });
  return data.item;
}

async function take(): Promise<void> {
  if (phase.value === "taking") return;
  phase.value = "taking";
  // Emptied, so that the same turn taken again is announced again.
  announcement.value = "";
  failure.value = "";
  alreadyDone.value = false;
  reservation.forget();
  try {
    const next = await claim();
    item.value = next;
    phase.value = next === null ? "none" : "working";
    if (next !== null) {
      announcement.value = `Turn ${shortTrace(next.traceId)} is ready.`;
      await reservation.hold(next.id);
    }
    await reread();
    await focusPanel();
  } catch (e) {
    item.value = null;
    phase.value = "failed";
    failure.value = errorMessage(e, "Could not take a turn.");
    await reread();
  }
}

const nothingToAsk = computed(() => queue.value?.fields.length === 0);
const canWork = computed(
  () =>
    canAnnotate.value &&
    !deleted.value &&
    queue.value?.archivedAt === null &&
    !nothingToAsk.value,
);
// The first turn is taken as soon as the person may work on the queue.
watch(
  canWork,
  (now) => {
    if (now && phase.value === "idle") void take();
  },
  { immediate: true },
);

/** False for an answer about a turn the person has left: it says nothing about the one on screen. */
function isCurrent(of: Item): boolean {
  return phase.value === "working" && item.value?.id === of.id;
}

/** After the reservation ran out: takes the same turn again, keeping what was written. */
async function reserveAgain(): Promise<void> {
  const current = item.value;
  if (current === null) return;
  failure.value = "";
  try {
    const next = await claim();
    if (!isCurrent(current)) return;
    if (next?.id === current.id) {
      await reservation.hold(current.id);
      // What the last save said about the lost reservation is no longer true.
      if (!lost.value) form.value?.clearFailure();
    } else {
      // Another turn came: it goes back, this screen keeps what was written.
      if (next !== null)
        await releaseAnnotationQueueItem({
          path: { ...path, itemId: next.id },
          throwOnError: true,
        });
      failure.value =
        "This turn cannot be reserved again: someone else has it or it is closed. Copy what you need, then take the next turn.";
    }
  } catch (e) {
    if (isCurrent(current))
      failure.value = errorMessage(e, "Could not reserve the turn.");
  }
  await reread();
}

/** A "not found" answer may mean the queue was deleted: reads the list again to say so. */
async function lookForQueue(error: unknown): Promise<void> {
  if (errorStatus(error) === 404) await queues.refetch();
}

/** Says how the save of a turn the person has already left ended. */
function lateAnswer(of: Item, outcome: string): void {
  previous.value = null;
  notice.value = `Turn ${shortTrace(of.traceId)}, which you left, ${outcome}`;
}

/** Saves the values of the form and closes the item, in one request. */
async function handOver(scores: EvalsNewScore[]) {
  const current = item.value;
  if (current === null) return null;
  commentDropped = false;
  notice.value = "";
  failure.value = "";
  if (completed.has(current.id)) {
    const { data } = await createScore({
      path: {
        projectId: env.projectId,
        environmentId: env.environmentId,
      },
      body: { traceId: current.traceId, scores },
      throwOnError: true,
    });
    commentDropped = data.commentDropped;
    return data;
  }
  try {
    const { data } = await completeAnnotationQueueItem({
      path: { ...path, itemId: current.id },
      body: { scores },
      throwOnError: true,
    });
    if (!isCurrent(current)) {
      lateAnswer(
        current,
        data.scores.length > 0
          ? "was saved."
          : "was already completed: nothing was written by this save.",
      );
      await reread();
      return null;
    }
    reservation.forget();
    if (data.scores.length === 0) {
      alreadyDone.value = true;
      await reread();
      return null;
    }
    completed.add(current.id);
    commentDropped = data.commentDropped;
    return data;
  } catch (e) {
    if (!isCurrent(current)) {
      lateAnswer(
        current,
        isNotHeld(e)
          ? "was not saved: it was no longer yours."
          : "may not have been saved: the request failed.",
      );
      await reread();
      return null;
    }
    if (isNotHeld(e)) lost.value = true;
    await lookForQueue(e);
    throw e;
  }
}

async function saved(): Promise<void> {
  const current = item.value;
  if (current === null) return;
  notice.value = commentDropped
    ? "Saved. The comment was not kept: this project does not store text."
    : "Saved.";
  const question =
    shown.value?.traceId === current.traceId ? shown.value.question : "";
  const quoted = question.length > 60 ? `${question.slice(0, 60)}…` : question;
  const suffix = quoted === "" ? "" : ` ("${quoted}")`;
  previous.value = {
    traceId: current.traceId,
    name: `turn ${shortTrace(current.traceId)}${suffix}`,
  };
  await take();
}

const skip = useMutation(skipAnnotationQueueItemMutation());
const release = useMutation(releaseAnnotationQueueItemMutation());
const busy = computed(() => skip.isPending.value || release.isPending.value);
const saving = computed(() => form.value?.saving ?? false);
/** The turn on screen is closed by this page: it stays only for what was written after the save. */
const done = computed(
  () => item.value !== null && completed.has(item.value.id),
);
type Move = "skip" | "release" | "next";
/** The move that waits for the person to accept losing sight of unsaved text, and the turn it was asked on. */
const asked = ref<{ move: Move; itemId: string } | null>(null);
const askOpen = computed({
  get: () => asked.value !== null,
  set: (open) => {
    if (!open) asked.value = null;
  },
});
watch(
  () => item.value?.id,
  () => {
    asked.value = null;
  },
);
/** A turn can be given up only while it is held, shown as workable and not being saved. */
const movable = computed(
  () =>
    phase.value === "working" &&
    canWork.value &&
    !busy.value &&
    !saving.value &&
    !lost.value &&
    !done.value &&
    !alreadyDone.value,
);
function ask(move: "skip" | "release"): void {
  const current = item.value;
  if (current === null || !movable.value) return;
  if (unsavedCount.value > 0) asked.value = { move, itemId: current.id };
  else void apply(move);
}
/** Leaves a turn that cannot be saved (lost or done elsewhere) for the next one. */
function next(): void {
  const current = item.value;
  if (current !== null && unsavedCount.value > 0)
    asked.value = { move: "next", itemId: current.id };
  else void take();
}
function confirmMove(): void {
  const wanted = asked.value;
  asked.value = null;
  if (wanted === null || item.value?.id !== wanted.itemId) return;
  void apply(wanted.move);
}
const DISCARD: Record<Move, { title: string; text: string; label: string }> = {
  skip: {
    title: "Skip this turn?",
    text: "What you wrote is not saved and is lost.",
    label: "Skip",
  },
  release: {
    title: "Release this turn?",
    text: "What you wrote is not saved. It stays only while this page is open, if the turn comes to you again.",
    label: "Release",
  },
  next: {
    title: "Take the next turn?",
    text: "What you wrote on this turn is not saved. Copy what you need first.",
    label: "Take the next turn",
  },
};
const discard = computed(() => {
  const move = asked.value?.move ?? "skip";
  if (move !== "next" || !saving.value) return DISCARD[move];
  return {
    ...DISCARD.next,
    text: "The save of this turn has no answer yet, so it is not known whether it is saved. Copy what you need first.",
  };
});
/** Why the form cannot save now. */
const blocked = computed(() => {
  if (deleted.value)
    return "This queue was deleted. What you wrote is not saved: copy what you need.";
  if (!canWork.value)
    return "This queue cannot be worked any more. What you wrote is not saved: copy what you need.";
  if (busy.value) return "Wait: the turn is being given up.";
  if (shown.value?.traceId !== item.value?.traceId)
    return "Saving waits until the turn is shown.";
  return undefined;
});
/** Where the scores of the turn on screen are read, once it is done: its turn page, else its trace. */
const turnLink = computed(() => {
  const current = item.value;
  const found = shown.value;
  if (found !== null && found.traceId === current?.traceId)
    return { path: env.pathOf(`turns/${found.ref}`), query: {} };
  return traceTo(env.pathOf, current?.traceRef ?? "");
});
async function apply(move: Move): Promise<void> {
  if (move === "next") return take();
  const current = item.value;
  if (current === null || busy.value) return;
  notice.value = "";
  failure.value = "";
  const variables = { path: { ...path, itemId: current.id } };
  try {
    if (move === "skip") await skip.mutateAsync(variables);
    else await release.mutateAsync(variables);
  } catch (e) {
    if (!isCurrent(current)) return;
    if (isNotHeld(e)) lost.value = true;
    failure.value = errorMessage(e, `Could not ${move} the turn.`);
    await lookForQueue(e);
    return;
  }
  if (!isCurrent(current)) return reread();
  reservation.forget();
  previous.value = null;
  if (move === "skip") {
    notice.value = "Skipped.";
    await take();
  } else {
    item.value = null;
    phase.value = "released";
    notice.value = "Released. The turn is free again.";
    await reread();
    await focusPanel();
  }
}

// What is written and not saved lives on this page only.
const leaving = "Some of what you wrote is not saved. Leave anyway?";
onBeforeRouteLeave(() => unsavedCount.value === 0 || window.confirm(leaving));
useEventListener(window, "beforeunload", (event) => {
  if (unsavedCount.value > 0) event.preventDefault();
});

/** The like or dislike button of the field that has the focus, or of the first like field. */
function press(testid: string): void {
  const button = `[data-testid="${testid}"]`;
  const focused = document.activeElement
    ?.closest('[data-testid="annotation-field"]')
    ?.querySelector<HTMLElement>(button);
  (focused ?? panel.value?.querySelector<HTMLElement>(button))?.click();
}
function save(): void {
  panel.value
    ?.querySelector<HTMLElement>('[data-testid="queue-save-next"]')
    ?.click();
}
/** An open dialog, menu or list takes the keys for itself. */
const OVERLAYS =
  '[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"]';
/** Controls that type or search with letters. */
const LETTER_CONTROLS =
  'textarea, input:not([type="range"]):not([type="checkbox"]), select, [contenteditable="true"], [role="combobox"]';
/** The key event is for this page: not for the sidebar, nor for what is open over the page. */
function ownKey(
  event: KeyboardEvent,
  target: EventTarget | null,
): target is HTMLElement {
  if (event.defaultPrevented || event.repeat || event.altKey) return false;
  if (!(target instanceof HTMLElement) || phase.value !== "working")
    return false;
  const inPage =
    target === document.body ||
    target.closest('[data-testid="queue-workspace"]') !== null;
  return inPage && document.querySelector(OVERLAYS) === null;
}
const LETTERS: Record<string, () => void> = {
  s: () => ask("skip"),
  r: () => ask("release"),
  "1": () => press("annotation-like"),
  "2": () => press("annotation-dislike"),
};
useEventListener(window, "keydown", (event: KeyboardEvent) => {
  const target = event.target;
  if (!ownKey(event, target)) return;
  if (event.ctrlKey || event.metaKey) {
    if (event.key !== "Enter") return;
    event.preventDefault();
    save();
    return;
  }
  if (target.closest(LETTER_CONTROLS)) return;
  if (event.key === "Enter") {
    // A focused button or link keeps its own Enter.
    if (target.closest("button, a, summary")) return;
    event.preventDefault();
    save();
  } else LETTERS[event.key]?.();
});

/** What a row of the list says of its turn. */
function stateOf(row: Item): string {
  if (row.status === "skipped")
    return row.completedBy === userId.value ? "Skipped by you" : "Skipped";
  if (row.status === "done")
    return row.completedBy === userId.value ? "Done by you" : "Done";
  if (row.claimedBy !== null && row.claimedBy !== userId.value)
    return "Reserved by someone else";
  if (row.assignedTo === null) return "Not assigned";
  return row.assignedTo === userId.value
    ? "Assigned to you"
    : "Assigned to someone else";
}

const counts = computed(() => queue.value?.counts);
const total = computed(() =>
  counts.value === undefined
    ? 0
    : counts.value.pending + counts.value.done + counts.value.skipped,
);
const emptyText = computed(() => {
  if (total.value === 0)
    return 'This queue is empty. Add turns with "Send to queue" from a turn, Conversations or Traces.';
  if (counts.value?.pending === 0)
    return "All done: no turn is left to review.";
  return "No pending turn can be taken: they are reserved or assigned to other people, or their spans are no longer stored.";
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
          v-if="counts"
          class="text-muted-foreground tabular-nums"
          data-testid="queue-progress"
          >{{ counts.done }} of {{ total }} done · {{ counts.pending }} pending
          · {{ counts.skipped }} skipped</span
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
        <div
          role="status"
          :class="
            notice
              ? 'flex flex-col gap-1 border-b border-border px-4 py-2 text-sm'
              : 'sr-only'
          "
        >
          <p v-if="notice" class="text-success" data-testid="queue-notice">
            {{ notice }}
          </p>
          <PreviousScores
            v-if="previous !== null"
            :key="previous.traceId"
            :project-id="env.projectId"
            :environment-id="env.environmentId"
            :trace-id="previous.traceId"
            :name="previous.name"
          />
        </div>
        <p
          v-if="failure"
          role="alert"
          class="border-b border-border px-4 py-2 text-sm text-destructive"
          data-testid="queue-error"
        >
          {{ failure }}
        </p>
        <div
          class="grid min-w-0 flex-1 content-start lg:min-h-0 lg:grid-cols-[14rem_minmax(0,1fr)_20rem] lg:grid-rows-[minmax(0,1fr)] lg:content-stretch"
        >
          <nav
            class="order-3 min-w-0 border-t border-border lg:order-1 lg:overflow-y-auto lg:border-t-0 lg:border-r"
            aria-label="Turns of the queue"
          >
            <ViewError
              v-if="items.isError.value && !deleted"
              class="m-3"
              what="the turns"
              @retry="void items.refetch()"
            />
            <ul data-testid="queue-items">
              <li
                v-for="row in rows"
                :key="row.id"
                :class="[
                  'border-b border-border px-3.5 py-2 text-[13px]',
                  row.id === item?.id && 'bg-accent',
                ]"
                :aria-current="row.id === item?.id ? 'true' : undefined"
                :data-status="row.status"
                data-testid="queue-item"
              >
                <span class="block font-mono"
                  >Turn {{ shortTrace(row.traceId) }}</span
                >
                <span class="text-muted-foreground">{{
                  row.id === item?.id && row.status === "pending"
                    ? "You are on this turn"
                    : stateOf(row)
                }}</span>
              </li>
            </ul>
            <Button
              v-if="items.hasNextPage.value"
              variant="outline"
              size="sm"
              class="m-3"
              :disabled="items.isFetchingNextPage.value"
              data-testid="queue-items-more"
              @click="void items.fetchNextPage()"
              >Load more</Button
            >
          </nav>

          <template v-if="phase === 'working' && item">
            <div
              :key="item.id"
              class="order-1 min-w-0 lg:order-2 lg:overflow-y-auto"
            >
              <QueueTurn
                :environment-id="env.environmentId"
                :trace-id="item.traceId"
                @shown="(turn) => (shown = turn)"
              />
            </div>
            <div
              ref="panel"
              tabindex="-1"
              class="order-2 lg:overflow-y-auto flex min-w-0 flex-col gap-3 border-t border-border p-3.5 outline-none focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:ring-inset lg:order-3 lg:border-t-0 lg:border-l"
              aria-label="Your annotation and its keys"
              role="group"
              :data-item="item.traceId"
              data-testid="queue-panel"
            >
              <div
                v-if="lost"
                role="alert"
                class="flex flex-col gap-2 text-sm text-warning"
                data-testid="queue-notice-lost"
              >
                <p v-if="saving">
                  Your reservation of this turn ran out while the save was on
                  its way. It is not known yet whether it is saved.
                </p>
                <p v-else>
                  Your reservation of this turn ran out or was lost. What you
                  wrote stays here and is not saved.
                </p>
                <div class="flex flex-wrap gap-2">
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
                    @click="next"
                    >Take the next turn</Button
                  >
                </div>
              </div>
              <div
                v-if="done && !saving && unsavedCount > 0"
                role="alert"
                class="flex flex-col gap-2 text-sm text-warning"
                data-testid="queue-notice-done-unsaved"
              >
                <p>
                  This turn is done. What you wrote after the save was sent is
                  not saved: save it, or take the next turn.
                </p>
                <Button
                  size="sm"
                  class="w-fit"
                  data-testid="queue-next"
                  @click="next"
                  >Take the next turn</Button
                >
              </div>
              <div
                v-if="alreadyDone"
                role="alert"
                class="flex flex-col gap-2 text-sm text-warning"
                data-testid="queue-notice-already-done"
              >
                <p>
                  This turn was already completed, for example in another tab or
                  by a save whose answer was lost. Nothing was written now: your
                  values may be saved already.
                  <RouterLink
                    :to="turnLink"
                    target="_blank"
                    class="text-primary underline underline-offset-2"
                    data-testid="queue-check-turn"
                    >Check the turn (new tab)</RouterLink
                  >
                </p>
                <Button
                  size="sm"
                  class="w-fit"
                  data-testid="queue-next"
                  @click="next"
                  >Take the next turn</Button
                >
              </div>
              <AnnotationForm
                :key="item.id"
                ref="form"
                :project-id="env.projectId"
                :environment-id="env.environmentId"
                :trace-id="item.traceId"
                :field-ids="fieldIds"
                allow-unchanged
                :blocked="blocked"
                :hand-over="handOver"
                @saved="saved"
              >
                <template #actions>
                  <Button
                    type="button"
                    variant="outline"
                    :disabled="!movable"
                    data-testid="queue-skip"
                    @click="ask('skip')"
                    >Skip</Button
                  >
                  <Button
                    type="button"
                    variant="ghost"
                    :disabled="!movable"
                    data-testid="queue-release"
                    @click="ask('release')"
                    >Release</Button
                  >
                </template>
              </AnnotationForm>
              <ul
                class="flex flex-col gap-1 text-xs text-muted-foreground"
                aria-label="Keys"
                data-testid="queue-keys"
              >
                <li><Kbd>1</Kbd> like, <Kbd>2</Kbd> dislike</li>
                <li>
                  <Kbd>Tab</Kbd> next control, <Kbd>←</Kbd> <Kbd>→</Kbd> set a 0
                  to 1 value
                </li>
                <li>
                  <Kbd>Enter</Kbd> save and next (<Kbd>Ctrl</Kbd>
                  <Kbd>Enter</Kbd> from a text box)
                </li>
                <li><Kbd>s</Kbd> skip, <Kbd>r</Kbd> release</li>
              </ul>
              <p class="text-xs text-muted-foreground">
                Skip closes the turn with no score. Release gives it back, and
                it can come to you again. Scores of other people and of judges
                stay hidden until you save.
              </p>
            </div>
          </template>
          <div
            v-else-if="!canWork"
            class="order-1 p-4 text-sm text-muted-foreground lg:order-2 lg:col-span-2"
          >
            <p v-if="total === 0" data-testid="queue-empty">
              This queue is empty.
            </p>
          </div>
          <div
            v-else
            ref="panel"
            tabindex="-1"
            class="order-1 flex flex-col items-start gap-3 p-4 text-sm outline-none lg:order-2 lg:col-span-2"
          >
            <Skeleton
              v-if="phase === 'taking' || phase === 'idle'"
              class="h-24 w-full"
            />
            <template v-else-if="phase === 'released'">
              <p>
                The next turn can be the one you released. To pass over it, skip
                it.
              </p>
              <Button data-testid="queue-next" @click="take"
                >Take the next turn</Button
              >
            </template>
            <template v-else>
              <p v-if="phase === 'none'" data-testid="queue-empty">
                {{ emptyText }}
              </p>
              <Button
                variant="outline"
                data-testid="queue-next"
                @click="take"
                >{{ phase === "failed" ? "Try again" : "Check again" }}</Button
              >
            </template>
          </div>
        </div>
      </template>
      <ConfirmDialog
        v-model:open="askOpen"
        :title="discard.title"
        :description="discard.text"
        :confirm-label="discard.label"
        testid="queue-discard"
        @confirm="confirmMove"
      />
    </EdgePage>
  </EnvironmentBoundary>
</template>
