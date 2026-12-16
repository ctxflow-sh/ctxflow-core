<script setup lang="ts">
/**
 * A conversation in three blocks: the turn selected (middle), the panel under it (Timeline, Lineage,
 * Detail) and the list of turns (a fixed right column from `lg`, a strip above the turn on a tablet,
 * the screen itself on a phone until a turn is picked). The selected turn is `?turn=<ref>`; with none,
 * the first turn opens. `turns/:turnRef` redirects here.
 */
import { useInfiniteQuery } from "@tanstack/vue-query";
import { useMediaQuery, useTitle } from "@vueuse/core";
import { computed, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import QueryState from "@/components/app/QueryState.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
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
import { orpc } from "@/lib/orpc";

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
    ...orpc.envActivity.conversations.turns.infiniteOptions({
      input: (cursor: string | undefined) => ({
        environmentId: view.environmentId,
        conversationRef: conversationRef.value,
        limit: PAGE,
        ...(cursor === undefined ? {} : { cursor }),
      }),
      initialPageParam: undefined,
      getNextPageParam: (last) => last.nextCursor ?? undefined,
    }),
    enabled: view.ready.value,
  })),
);
const turns = computed(() => data.value?.pages.flatMap((p) => p.items) ?? []);
const first = computed(() => turns.value[0]);

const phone = useMediaQuery("(max-width: 767px)");
const wide = useMediaQuery("(min-width: 1024px)");
const layout = computed(() => {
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
const detail = useTurnDetail(current);
const position = computed(() => detail.data.value?.conversation ?? null);

/** A conversation that does not exist is a 404 of the whole page, like an unknown environment. */
const failure = pageFailure(view, error);
useTitle("Conversation · ctxflow");
const turnTo = (ref: string) => selection.turnLocation(ref);
</script>

<template>
  <div class="flex min-h-0 flex-1 flex-col lg:overflow-hidden" data-page-edge>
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
        edge
        :state="view.state.value"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="view.recheck"
      >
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
          <p
            class="m-4 rounded-lg border border-dashed border-border p-10 text-center text-sm text-muted-foreground"
            data-testid="conversation-no-turns"
          >
            This conversation has no turns yet.
            <RouterLink
              :to="view.pathOf('conversations')"
              class="text-primary underline-offset-4 hover:underline"
              >Back to conversations</RouterLink
            >
          </p>
        </template>
        <div
          v-else
          class="flex min-h-0 flex-1 flex-col lg:grid lg:grid-cols-[minmax(0,1fr)_20rem] lg:grid-rows-[minmax(0,1fr)]"
          data-testid="conversation-workspace"
        >
          <template v-if="phone && current === null">
            <ViewHeader title="Conversation" />
          </template>
          <TurnList
            v-if="!phone || current === null"
            class="lg:order-last"
            :turns="turns"
            :current-ref="current"
            :prev-ref="position?.prevTurnRef ?? null"
            :next-ref="position?.nextTurnRef ?? null"
            :turn-count="position?.turnCount ?? turns.length"
            :layout="layout"
            :has-more="hasNextPage"
            :loading-more="isFetchingNextPage"
            :turn-to="turnTo"
            @more="void fetchNextPage()"
          />
          <TurnBlocks
            v-if="current !== null"
            :turn-ref="current"
            :back-to-list="phone"
            @back="selection.closeTurn()"
          />
        </div>
      </EnvironmentGate>
    </QueryState>
  </div>
</template>
