<script setup lang="ts">
/**
 * A turn by its ref. A turn of a conversation redirects to the conversation: to its Detail tab on that turn,
 * to its Chat tab on that answer for `?view=chat` and links to the scores, or to its Scores tab for
 * `?view=scores`. A turn with no conversation (a pipeline step's agent run, a lone call) keeps this URL, with
 * the same three tabs.
 */
import EdgePage from "@/components/app/EdgePage.vue";
import { computed, watch } from "vue";
import { useRoute, useRouter, type LocationQueryRaw } from "vue-router";
import ChatBar from "@/components/chat/ChatBar.vue";
import ChatScreen from "@/components/chat/ChatScreen.vue";
import ConversationScores from "@/components/scores/ConversationScores.vue";
import QueryState from "@/components/app/QueryState.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import TurnBlocks from "@/components/views/TurnBlocks.vue";
import { Skeleton } from "@/components/ui/skeleton";
import {
  pageFailure,
  useEnvironmentView,
} from "@/composables/useEnvironmentView";
import { provideAnnotationDrafts } from "@/composables/useAnnotationDrafts";
import { useLeaveWarning } from "@/composables/useLeaveWarning";
import { useTurnDetail } from "@/composables/useTurnDetail";

const view = useEnvironmentView();
const drafts = provideAnnotationDrafts();
useLeaveWarning(
  () => drafts.touched().length > 0,
  () => drafts.writing(),
);
const route = useRoute();
const router = useRouter();
const turnRef = String(route.params.turnRef);
const chat = computed(
  () => route.query.view === "chat" || route.query.panel === "scores",
);
const scores = computed(() => route.query.view === "scores");
// The chat does not read the turn: that read brings the scores of everyone, the chat only the person's.
const {
  data: detail,
  error,
  isPending,
} = useTurnDetail(() => (chat.value || scores.value ? null : turnRef));
const failure = pageFailure(view, error);

/** The query of the new URL: the old `?chain=` link opens the lineage panel on that item. */
function redirectQuery(): LocationQueryRaw {
  const { chain, panel } = route.query;
  const rest = Object.fromEntries(
    Object.entries(route.query).filter(
      ([key]) => !["chain", "view", "panel"].includes(key),
    ),
  );
  if (chat.value) return { ...rest, answer: turnRef };
  if (scores.value) return { ...rest, view: "scores" };
  return {
    ...rest,
    ...(panel === undefined ? {} : { panel }),
    view: "detail",
    turn: turnRef,
    ...(typeof chain === "string" ? { panel: "lineage", item: chain } : {}),
  };
}
const conversationRef = computed(() => detail.value?.conversationRef ?? null);
function redirect(ref: string | null): void {
  if (ref === null) return;
  void router.replace({
    path: view.pathOf(`conversations/${ref}`),
    query: redirectQuery(),
  });
}
watch(conversationRef, redirect, { immediate: true });
</script>

<template>
  <ConversationScores
    v-if="scores"
    :source="{ turnRef }"
    :chat-to="{ query: { view: 'chat' } }"
    :detail-to="{ query: {} }"
    :answer-to="() => ({ query: { view: 'chat' } })"
    @elsewhere="redirect"
  />
  <ChatScreen
    v-else-if="chat"
    :source="{ turnRef }"
    :start-turn="turnRef"
    :chat-to="{ query: { view: 'chat' } }"
    :detail-to="() => ({ query: {} })"
    :expected="null"
    @elsewhere="redirect"
  />
  <EdgePage v-else workspace>
    <QueryState
      :pending="
        view.pending.value ||
        (view.ready.value && isPending) ||
        conversationRef !== null
      "
      :error="failure"
      @retry="view.reload()"
    >
      <template #loading>
        <div
          class="flex min-h-0 flex-1 flex-col gap-3 p-4"
          data-testid="turn-loading"
        >
          <Skeleton class="h-7 w-2/5" />
          <Skeleton class="h-40 w-full" />
        </div>
      </template>
      <EnvironmentGate
        :state="view.state.value"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="view.recheck"
      >
        <ChatBar
          current="detail"
          :chat-to="{ query: { view: 'chat' } }"
          :detail-to="{ query: route.query }"
          :selection="
            detail ? () => ({ traceIds: [detail?.traceId ?? ''] }) : null
          "
          what="this turn"
        />
        <TurnBlocks :turn-ref="turnRef" />
      </EnvironmentGate>
    </QueryState>
  </EdgePage>
</template>
