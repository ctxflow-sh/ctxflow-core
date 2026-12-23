<script setup lang="ts">
/**
 * The Detail tab of a conversation, in three blocks: the turn selected (middle), the panel under it (Timeline,
 * Lineage, Detail) and the list of turns (a fixed right column from `lg`, a strip above the turn on a tablet,
 * the screen itself on a phone until a turn is picked). The selected turn is `?turn=<ref>`; with none,
 * the first turn opens.
 */
import ChatBar from "@/components/chat/ChatBar.vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import { useInfiniteQuery } from "@tanstack/vue-query";
import { useMediaQuery, useTitle } from "@vueuse/core";
import { computed, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import QueryState from "@/components/app/QueryState.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import TurnConversationHeader from "@/components/views/TurnConversationHeader.vue";
import TurnBlocks from "@/components/views/TurnBlocks.vue";
import TurnList from "@/components/views/TurnList.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Skeleton } from "@/components/ui/skeleton";
import {
  pageFailure,
  useEnvironmentView,
} from "@/composables/useEnvironmentView";
import { useTurnDetail } from "@/composables/useTurnDetail";
import { useTurnSelection } from "@/composables/useTurnSelection";
import { isAbort } from "@/lib/errors";
import { listConversationTurnsInfiniteQueryKey } from "@/generated/api/@tanstack/vue-query.gen";
import { listConversationTurns } from "@/generated/api/sdk.gen";
import type { AnalyticsTurnPage } from "@/generated/api/types.gen";

/** Turns per page of the list. */
const PAGE = 50;

const view = useEnvironmentView();
const route = useRoute();
const router = useRouter();
const selection = useTurnSelection();
const conversationRef = computed(() => String(route.params.conversationRef));
const {
  data,
  error,
  isPending,
  hasNextPage,
  isFetchingNextPage,
  fetchNextPage,
  refetch: refresh,
} = useInfiniteQuery(
  computed(() => ({
    queryKey: listConversationTurnsInfiniteQueryKey({
      path: {
        environmentId: view.environmentId,
        conversationRef: conversationRef.value,
      },
      query: { limit: PAGE },
    }),
    queryFn: async ({
      pageParam,
      signal,
    }: {
      pageParam: string | undefined;
      signal: AbortSignal;
    }) =>
      (
        await listConversationTurns({
          path: {
            environmentId: view.environmentId,
            conversationRef: conversationRef.value,
          },
          query: {
            limit: PAGE,
            ...(pageParam === undefined ? {} : { cursor: pageParam }),
          },
          signal,
          throwOnError: true,
        })
      ).data,
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last: AnalyticsTurnPage) => last.nextCursor ?? undefined,
    enabled: view.ready.value,
  })),
);
const turns = computed(() => data.value?.pages.flatMap((p) => p.items) ?? []);
const first = computed(() => turns.value[0]);

const phone = useMediaQuery("(max-width: 767px)");
const wide = useMediaQuery("(min-width: 1024px)");
const layout = computed<"list" | "side" | "strip">(() => {
  if (phone.value) return "list";
  return wide.value ? "side" : "strip";
});
/** The open turn: the URL's, else the first one (not on a phone, which opens on the list). */
const current = computed(
  () =>
    selection.turn.value ?? (phone.value ? null : (first.value?.ref ?? null)),
);
// A conversation opens on its first turn, and the URL says it, so the link can be shared.
watch(
  [first, phone, () => selection.turn.value],
  ([head, onPhone, picked]) => {
    if (head === undefined || onPhone || picked !== null) return;
    void router.replace({ query: { ...route.query, turn: head.ref } });
  },
  { immediate: true },
);
// The open turn, or the first one on a phone's list: it names the conversation and its totals.
const head = useTurnDetail(() => current.value ?? first.value?.ref ?? null);
const position = computed(() => head.data.value?.conversation ?? null);
// A turn beyond the loaded pages (a deep link to turn 120): keep loading until the list holds it. Only for a
// turn of this conversation: another conversation's turn, or one that does not exist, would load every page.
const inThisConversation = computed(
  () => head.data.value?.conversationRef === conversationRef.value,
);
watch(
  [current, turns, hasNextPage, isFetchingNextPage, inThisConversation],
  ([ref, loaded, more, busy, mine]) => {
    if (ref === null || !more || busy || !mine) return;
    if (!loaded.some((t) => t.ref === ref)) void fetchNextPage();
  },
);
/** What the list shows; the same on every layout. */
const listProps = computed(() => ({
  turns: turns.value,
  currentRef: current.value,
  prevRef: position.value?.prevTurnRef ?? null,
  nextRef: position.value?.nextTurnRef ?? null,
  turnCount: position.value?.turnCount ?? turns.value.length,
  layout: layout.value,
  hasMore: hasNextPage.value,
  loadingMore: isFetchingNextPage.value,
  turnTo,
}));

/** A conversation that does not exist is a 404 of the whole page, like an unknown environment. */
const failure = pageFailure(view, error);
useTitle("Conversation · ctxflow");
const turnTo = (ref: string) => selection.turnLocation(ref);
</script>

<template>
  <EdgePage workspace>
    <QueryState
      :pending="view.pending.value || (view.ready.value && isPending)"
      :error="failure"
      @retry="view.reload()"
    >
      <template #loading>
        <div
          class="flex min-h-0 flex-1 flex-col gap-3 p-4"
          data-testid="conversation-loading"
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
          :chat-to="{ query: current === null ? {} : { answer: current } }"
          :detail-to="{ query: route.query }"
          :selection="() => ({ conversationRef })"
          what="every turn of this conversation"
        />
        <template v-if="error && !isAbort(error)">
          <ViewHeader title="Conversation" />
          <ViewError
            class="m-4"
            what="the conversation"
            @retry="void refresh()"
          />
        </template>
        <template v-else-if="first === undefined">
          <ViewHeader title="Conversation" />
          <PanelEmpty
            class="m-4 p-10 text-center"
            data-testid="conversation-no-turns"
          >
            This conversation has no turns yet.
            <RouterLink
              :to="view.pathOf('conversations')"
              class="text-primary underline-offset-4 hover:underline"
              >Back to conversations</RouterLink
            >
          </PanelEmpty>
        </template>
        <div
          v-else
          class="flex min-h-0 flex-1 flex-col lg:grid lg:grid-cols-[minmax(0,1fr)_20rem] lg:grid-rows-[minmax(0,1fr)]"
          data-testid="conversation-workspace"
        >
          <template v-if="phone && current === null">
            <ViewHeader title="Conversation" />
            <TurnConversationHeader
              v-if="head.data.value"
              :turn="head.data.value"
            />
          </template>
          <TurnList
            v-if="layout !== 'strip' && (!phone || current === null)"
            v-bind="listProps"
            class="lg:order-last"
            @more="void fetchNextPage()"
          />
          <TurnBlocks
            v-if="current !== null"
            :turn-ref="current"
            :back-to-list="phone"
            @back="selection.closeTurn()"
          >
            <template v-if="layout === 'strip'" #after-header>
              <TurnList v-bind="listProps" @more="void fetchNextPage()" />
            </template>
          </TurnBlocks>
        </div>
      </EnvironmentGate>
    </QueryState>
  </EdgePage>
</template>
