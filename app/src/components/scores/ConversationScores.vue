<script setup lang="ts">
/**
 * The Scores tab: what everybody scored in one conversation, or in a turn that has none. The scores of the
 * conversation itself, the figures of all its answers by field and kind of author, and one row per answer.
 */
import { useInfiniteQuery, keepPreviousData } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, watch } from "vue";
import {
  RouterLink,
  useRoute,
  useRouter,
  type RouteLocationRaw,
} from "vue-router";
import EdgePage from "@/components/app/EdgePage.vue";
import QueryState from "@/components/app/QueryState.vue";
import ChatBar from "@/components/chat/ChatBar.vue";
import AnswerScores from "@/components/scores/AnswerScores.vue";
import ScoreSummaryTable from "@/components/scores/ScoreSummaryTable.vue";
import StepScoresNote from "@/components/scores/StepScoresNote.vue";
import WholeConversationScores from "@/components/scores/WholeConversationScores.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Skeleton } from "@/components/ui/skeleton";
import {
  pageFailure,
  useEnvironmentView,
} from "@/composables/useEnvironmentView";
import { useOrgRole } from "@/composables/useOrgRole";
import { chatAbout } from "@/lib/chat-about";
import { useJudgeNames } from "@/composables/useJudgeNames";
import { useConversationScoreRows } from "@/composables/useConversationScoreRows";
import { getConversationScoresInfiniteQueryKey } from "@/generated/api/@tanstack/vue-query.gen";
import { getConversationScores } from "@/generated/api/sdk.gen";
import { cursorPages } from "@/lib/cursor-pages";

/** Answers per page. */
const PAGE = 50;

const props = defineProps<{
  /** A conversation, or a turn that has none. */
  source: { conversationRef: string } | { turnRef: string };
  chatTo: RouteLocationRaw;
  detailTo: RouteLocationRaw;
  /** The Chat tab on one answer. */
  answerTo: (turnRef: string) => RouteLocationRaw;
}>();
/** The turn of the address belongs to a conversation, which has the address of its scores. */
const emit = defineEmits<{ elsewhere: [conversationRef: string] }>();

const view = useEnvironmentView();
const route = useRoute();
const router = useRouter();
const { can } = useOrgRole();
const scoredOnly = computed(() => route.query.scored === "1");
function setScoredOnly(on: boolean): void {
  const rest = Object.fromEntries(
    Object.entries(route.query).filter(([key]) => key !== "scored"),
  );
  void router.replace({ query: on ? { ...rest, scored: "1" } : rest });
}

const query = useInfiniteQuery(
  computed(() => {
    const path = { environmentId: view.environmentId };
    const input = {
      ...props.source,
      limit: PAGE,
      ...(scoredOnly.value ? { scoredOnly: true } : {}),
    };
    return {
      queryKey: getConversationScoresInfiniteQueryKey({ path, query: input }),
      ...cursorPages(
        async (at, signal) =>
          (
            await getConversationScores({
              path,
              query: { ...input, ...at },
              signal,
              throwOnError: true,
            })
          ).data,
      ),
      placeholderData: keepPreviousData,
      // A judge or the application may have scored since the last look.
      refetchOnMount: "always" as const,
      enabled: view.ready.value,
    };
  }),
);
const failure = pageFailure(view, query.error);
useTitle("Scores · ctxflow");

const head = computed(() => query.data.value?.pages[0]);
const answers = computed(
  () => query.data.value?.pages.flatMap((p) => p.items) ?? [],
);
const conversationRef = computed(() => head.value?.conversationRef ?? null);
watch(
  conversationRef,
  (ref) => {
    if ("turnRef" in props.source && ref !== null) emit("elsewhere", ref);
  },
  { immediate: true },
);
const whole = useConversationScoreRows(
  { projectId: view.projectId, environmentId: view.environmentId },
  () => ("conversationRef" in props.source ? conversationRef.value : null),
);
const stepTo = computed(() => {
  const turnRef = head.value?.stepScoreTurnRef;
  return turnRef ? props.answerTo(turnRef) : null;
});
const judgeNames = useJudgeNames(view.projectId, () =>
  (head.value?.fields ?? []).some((f) => f.sources.some((s) => s.judges > 1)),
);
const nothing = computed(
  () =>
    head.value?.scoredCount === 0 &&
    !whole.loading.value &&
    !whole.failed.value &&
    whole.rows.value.length === 0,
);

const title = computed(() => head.value?.title ?? "Conversation");
const about = computed(() =>
  head.value === undefined
    ? []
    : chatAbout(view, head.value, head.value.startedAt),
);
const selection = computed(() => {
  if (head.value === undefined) return null;
  const ref = conversationRef.value;
  if (ref !== null) return () => ({ conversationRef: ref });
  const traceIds = answers.value.map((a) => a.traceId);
  return traceIds.length === 0 ? null : () => ({ traceIds });
});
</script>

<template>
  <EdgePage workspace>
    <QueryState
      :pending="view.pending.value"
      :error="failure"
      @retry="view.reload()"
    >
      <EnvironmentGate
        :state="view.state.value"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="view.recheck"
      >
        <ViewHeader :title="title" />
        <ChatBar
          current="scores"
          :chat-to="chatTo"
          :detail-to="detailTo"
          :selection="selection"
          :what="
            conversationRef === null
              ? 'this turn'
              : 'every turn of this conversation'
          "
          :about="about"
        />
        <div
          class="min-w-0 flex-1 px-4 pt-5 pb-16 sm:px-6 lg:overflow-y-auto"
          data-testid="conversation-scores"
        >
          <ViewError
            v-if="query.isError.value && head === undefined"
            what="the scores"
            @retry="void query.refetch()"
          />
          <div
            v-else-if="
              head === undefined ||
              (head.scoredCount === 0 && whole.loading.value)
            "
            class="flex flex-col gap-3"
            aria-busy="true"
            data-testid="conversation-scores-loading"
          >
            <span class="sr-only">Loading the scores…</span>
            <Skeleton class="h-10 w-1/3" />
            <Skeleton class="h-32 w-full" />
            <Skeleton class="h-32 w-full" />
          </div>
          <PanelEmpty
            v-else-if="nothing"
            class="mx-0"
            data-testid="conversation-scores-empty"
          >
            <p class="font-medium text-foreground">
              {{
                stepTo === null
                  ? "No scores yet."
                  : "No scores of whole answers."
              }}
            </p>
            <StepScoresNote
              v-if="stepTo !== null"
              class="mt-1"
              :count="head.stepScoreCount"
              :to="stepTo"
            />
            <p v-if="can({ score: ['annotate'] })" class="mt-1">
              To add one, open the
              <RouterLink
                :to="chatTo"
                class="rounded-sm text-primary underline underline-offset-4 outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
                >Chat</RouterLink
              >
              and use like or dislike under an answer, or the form beside it.
              Your application can send scores too.
            </p>
            <p v-else class="mt-1">
              Owners, admins and members annotate answers in the Chat. Your
              application can send scores too.
            </p>
          </PanelEmpty>
          <div v-else class="flex flex-col gap-7">
            <WholeConversationScores :whole="whole" />
            <ScoreSummaryTable
              v-if="head.fields.length > 0"
              :fields="head.fields"
              :scored="head.scoredCount"
              :total="head.turnCount"
            >
              <StepScoresNote
                v-if="stepTo !== null"
                :count="head.stepScoreCount"
                :to="stepTo"
              />
            </ScoreSummaryTable>
            <StepScoresNote
              v-else-if="stepTo !== null"
              class="text-[13px] text-muted-foreground"
              :count="head.stepScoreCount"
              :to="stepTo"
            />
            <AnswerScores
              :answers="answers"
              :fields="head.fields"
              :answer-to="answerTo"
              :judge-names="judgeNames"
              :scored-only="scoredOnly"
              :more="query.hasNextPage.value"
              :busy="query.isFetchingNextPage.value"
              :failed="query.isFetchNextPageError.value || query.isError.value"
              @update:scored-only="setScoredOnly"
              @more="void query.fetchNextPage()"
            />
          </div>
        </div>
      </EnvironmentGate>
    </QueryState>
  </EdgePage>
</template>
