/**
 * The conversation of a queue on screen: it is the one of the address (`?conversation=`), so that a reload and
 * back and forward open the same one. Opening takes it for the person when its turns can be taken.
 */
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useReservation } from "@/composables/useReservation";
import { useQueryParam } from "@/composables/useQueryParam";
import { errorMessage, errorStatus } from "@/lib/errors";
import {
  listAnnotationQueueConversations,
  renewAnnotationQueueConversation,
  takeAnnotationQueueConversation,
  takeNextAnnotationQueueItem,
} from "@/generated/api/sdk.gen";
import type { EvalsQueueConversationBody as Conversation } from "@/generated/api/types.gen";

/** `released` after giving one back; `none` when there is none for this person; `missing` for a wrong address. */
export type QueuePhase =
  "loading" | "open" | "released" | "none" | "missing" | "failed";

/** The conversation of the queue on screen, and the moves that change which one it is. */
export function useQueueConversation(options: {
  path: { projectId: string; environmentId: string; queueId: string };
  /** The queue and the role are read: the address can be opened. */
  ready: () => boolean;
  /** The person can take turns of this queue. */
  canWork: () => boolean;
  /** A conversation was taken or could not be: the lists are stale. */
  changed: () => Promise<unknown>;
}) {
  const { path } = options;
  const route = useRoute();
  const router = useRouter();
  const param = useQueryParam();
  const wanted = computed(() => param("conversation") || null);
  const phase = ref<QueuePhase>("loading");
  const conversation = ref<Conversation | null>(null);
  const held = ref(false);
  const failure = ref("");
  const reservation = useReservation((conversationId) =>
    renewAnnotationQueueConversation({
      path: { ...path, conversationId },
      throwOnError: true,
    }),
  );
  /** Only the last thing asked for is shown. */
  let asked = 0;

  /** The row of a conversation in the list, reading pages until it is there. */
  async function listed(id: string): Promise<Conversation | null> {
    let cursor: string | undefined;
    do {
      const { data } = await listAnnotationQueueConversations({
        path,
        query: { limit: 100, ...(cursor === undefined ? {} : { cursor }) },
        throwOnError: true,
      });
      const found = data.items.find((c) => c.id === id);
      if (found !== undefined) return found;
      cursor = data.nextCursor ?? undefined;
    } while (cursor !== undefined);
    return null;
  }

  async function open(id: string): Promise<void> {
    const turn = ++asked;
    reservation.forget();
    failure.value = "";
    held.value = false;
    if (conversation.value?.id !== id) {
      conversation.value = null;
      phase.value = "loading";
    }
    try {
      let found: Conversation | null;
      let reserved = false;
      if (options.canWork()) {
        const { data } = await takeAnnotationQueueConversation({
          path: { ...path, conversationId: id },
          throwOnError: true,
        });
        ({ reserved, conversation: found } = data);
      } else found = await listed(id);
      if (turn !== asked) return;
      conversation.value = found;
      held.value = reserved;
      phase.value = found === null ? "missing" : "open";
      if (reserved) await reservation.hold(id);
    } catch (e) {
      if (turn !== asked) return;
      failure.value = errorMessage(e, "Could not open the conversation.");
      // What is already on screen stays, with what was typed on it.
      if (conversation.value === null)
        phase.value = errorStatus(e) === 404 ? "missing" : "failed";
    }
    await options.changed();
  }

  /** Reads the conversation on screen again, without taking anything; undefined when it is not there. */
  async function readAgain(id: string): Promise<Conversation | undefined> {
    const turn = asked;
    try {
      const row = await listed(id);
      if (turn !== asked || row === null) return undefined;
      conversation.value = row;
      return row;
    } catch {
      return undefined;
    }
  }

  /** The conversation the server gives this person next; without work, the first of the list. */
  async function next(replace = false): Promise<void> {
    const turn = ++asked;
    reservation.forget();
    failure.value = "";
    conversation.value = null;
    held.value = false;
    phase.value = "loading";
    try {
      let id: string | undefined;
      if (options.canWork()) {
        const { data } = await takeNextAnnotationQueueItem({
          path,
          throwOnError: true,
        });
        id = data.conversation?.id;
      } else {
        const { data } = await listAnnotationQueueConversations({
          path,
          query: { limit: 1 },
          throwOnError: true,
        });
        id = data.items[0]?.id;
      }
      if (turn !== asked) return;
      if (id === undefined) {
        phase.value = "none";
        await router.replace({ query: { ...route.query, conversation: [] } });
        await options.changed();
        return;
      }
      if (wanted.value === id) return await open(id);
      const location = { query: { ...route.query, conversation: id } };
      await (replace ? router.replace(location) : router.push(location));
    } catch (e) {
      if (turn !== asked) return;
      phase.value = "failed";
      failure.value = errorMessage(e, "Could not take a conversation.");
      await options.changed();
    }
  }

  /** After a release: the conversation leaves the screen until the person asks for another. */
  function released(): void {
    asked++;
    reservation.forget();
    conversation.value = null;
    held.value = false;
    phase.value = "released";
  }

  watch(
    [() => options.ready(), wanted],
    ([ready, id], [wasReady, before]) => {
      if (!ready || (wasReady === true && id === before)) return;
      if (id !== null) void open(id);
      else if (phase.value !== "none") void next(true);
    },
    { immediate: true },
  );

  return {
    wanted,
    phase,
    conversation,
    held,
    failure,
    lost: reservation.lost,
    open,
    readAgain,
    next,
    released,
    /** The reservation ended with the move of the person. */
    ended: () => {
      reservation.forget();
      held.value = false;
    },
  };
}
