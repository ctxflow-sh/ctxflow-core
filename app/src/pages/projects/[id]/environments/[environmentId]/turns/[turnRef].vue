<script setup lang="ts">
/** One turn: its context as rows, its tools, the answer in a line, and the turns of its conversation as one thread. */

import { computed, watch } from "vue";
import { useRoute, RouterLink } from "vue-router";
import { useNavOverride } from "@/composables/useShell";
import { useConversationsListQuery } from "@/composables/useConversationsListQuery";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { ChevronLeft, CircleCheck, CircleX, Workflow } from "@lucide/vue";
import { isAbort, isNotFound } from "@/lib/errors";
import { orpc } from "@/lib/orpc";
import type { TurnSummary } from "#shared/agent-read";
import QueryState from "@/components/app/QueryState.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import ConversationHeader from "@/components/views/ConversationHeader.vue";
import StoppedSignals from "@/components/views/StoppedSignals.vue";
import { formatDateTime } from "@/lib/format";
import { turnLabel } from "#shared/display-name";
import { stoppedSignals } from "@/lib/signals";
import { callRows, lowNoRetrieval, summaryOf } from "@/lib/turn-view";
import { TONE_TEXT } from "@/lib/state-tone";
import TurnThread from "@/components/views/TurnThread.vue";
import TurnTimeline from "@/components/views/TurnTimeline.vue";
import ViewError from "@/components/views/ViewError.vue";

const view = useEnvironmentView();
const route = useRoute();
const listQuery = useConversationsListQuery(view.environmentId);
const turnRef = String(route.params.turnRef);
const {
  data: detail,
  error,
  isPending,
  refetch: refresh,
} = useQuery(
  computed(() => ({
    ...orpc.envActivity.turns.get.queryOptions({
      input: { environmentId: view.environmentId, turnRef },
    }),
    enabled: view.ready.value,
  })),
);
/** A turn that does not exist is a 404 of the whole page, like an unknown environment. */
const failure = computed<unknown>(
  () => view.error.value ?? (isNotFound(error.value) ? error.value : null),
);
const turn = computed(() => detail.value ?? null);
/** The turn of a pipeline step goes back to its run, and the sidebar marks Pipelines. */
const step = computed(() => detail.value?.step ?? null);
const navOverride = useNavOverride();
// With `immediate` and the path of this page: a page that leaves later cannot clear the override of the one that arrives.
watch(
  step,
  (now) => {
    navOverride.value =
      now === null ? null : { id: "pipelines", path: route.path };
  },
  { immediate: true },
);
/** The texts of the turn, loaded after the page: they never delay the turn. */
const { data: textData, error: textError } = useQuery(
  computed(() => ({
    ...orpc.envActivity.turns.text.queryOptions({
      input: { environmentId: view.environmentId, turnRef },
    }),
    enabled: view.ready.value,
  })),
);
const text = computed(() => ({
  value:
    textError.value !== undefined && textError.value !== null
      ? null
      : (textData.value ?? undefined),
}));
const failed = computed(
  () =>
    error.value !== undefined && error.value !== null && !isAbort(error.value),
);

/**
 * A window of turns around the open one, for the thread rows only. The totals, the previous and
 * next turn come from `turn.conversation`, so a failed request here leaves the header and the
 * keys right and only the rows empty.
 */
const threadCall = orpc.envActivity.turns.neighbours.queryOptions({
  input: { environmentId: view.environmentId, turnRef },
});
const { data: threadData, isPending: threadPending } = useQuery(
  computed(() => ({
    ...threadCall,
    // The turn count is in the key: a new turn in the conversation fetches the window again.
    queryKey: [
      ...threadCall.queryKey,
      detail.value?.conversation?.turnCount ?? 0,
    ],
    enabled: detail.value !== undefined,
  })),
);
/** A failed request leaves the rows empty. */
const thread = computed<TurnSummary[]>(() => threadData.value ?? []);

const title = computed(() => {
  const t = turn.value;
  if (t === null) return "Turn";
  const label = turnLabel(t.seq);
  return t.startedAt === null
    ? label
    : `${label} · ${formatDateTime(t.startedAt)}`;
});
useTitle(() => `${title.value} · ctxflow`);
/** Stopped signals the turn surface needs: one warning, what the server computed stays. */
const stopped = computed(() =>
  stoppedSignals(view.caps.value, ["S3", "S4", "S5"]),
);
const missing = computed(() => ({
  tools: view.missing(["S3"]),
  retrieval: view.missing(["S4"]),
  metadata: view.missing(["S5"]),
}));

const calls = computed(() => (turn.value === null ? [] : callRows(turn.value)));
const summary = computed(() =>
  turn.value === null
    ? []
    : summaryOf(turn.value, calls.value, {
        retrieval: missing.value.retrieval.length === 0,
        tools: missing.value.tools.length === 0,
        noRetrieval: (turn.value.omissionsByKind.no_retrieval ?? 0) > 0,
        noRetrievalLow: lowNoRetrieval(turn.value) !== null,
      }),
);
/** Deep links: `?chunk=<ref>` opens a chunk row, `?call=<spanRef>` (the hashed span ref of the call) a tool row. */
const openChunk = computed(() => queryString(route.query.chunk));
const openCall = computed(() => queryString(route.query.call));
function queryString(v: unknown): string | null {
  return typeof v === "string" && v !== "" ? v : null;
}
</script>

<template>
  <QueryState
    :pending="
      view.pending.value ||
      (view.ready.value &&
        (isPending || (detail !== undefined && threadPending)))
    "
    :error="failure"
    @retry="view.reload()"
  >
    <div class="mx-auto max-w-5xl pb-16">
      <RouterLink
        v-if="step"
        :to="
          view.pathOf(step.runRef ? `pipelines/${step.runRef}` : 'pipelines')
        "
        class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
        data-testid="back-to-run"
      >
        <ChevronLeft class="size-4" /> {{ step.runName ?? "Pipelines" }}
      </RouterLink>
      <RouterLink
        v-else
        :to="{ path: view.pathOf('conversations'), query: listQuery }"
        class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
        data-testid="back-to-conversations"
      >
        <ChevronLeft class="size-4" /> Conversations
      </RouterLink>
      <EnvironmentGate
        :state="view.state.value"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="view.recheck"
      >
        <ViewError v-if="failed" what="the turn" @retry="refresh()" />
        <template v-else-if="turn">
          <ConversationHeader
            :user="turn.principalRef"
            :agent="turn.agent"
            :conversation-key="turn.conversationKey"
            :name="
              turn.conversation && {
                title: turn.conversation.title,
                topics: turn.conversation.topics,
                firstSeen: turn.conversation.firstSeen,
              }
            "
            :trace-id="turn.traceId"
            :trace-link="turn.span"
            :turn-count="turn.conversation?.turnCount ?? 1"
            :started-at="turn.conversation?.startedAt ?? turn.startedAt"
            :ended-at="turn.conversation?.endedAt ?? turn.endedAt"
            :omissions-by-kind="
              turn.conversation?.omissionsByKind ?? turn.omissionsByKind
            "
          />
          <TurnThread
            class="mt-3"
            :turns="thread ?? []"
            :current-id="turn.id"
            :prev-ref="turn.conversation?.prevTurnRef ?? null"
            :next-ref="turn.conversation?.nextTurnRef ?? null"
            :position="turn.conversation?.position ?? 1"
            :turn-count="turn.conversation?.turnCount ?? 1"
            :turn-to="(ref) => view.pathOf(`turns/${ref}`)"
          >
            <StoppedSignals :signals="stopped" />
            <div :key="turn.id" class="mt-6 flex flex-col gap-6">
              <header>
                <p
                  v-if="step"
                  class="mb-1 flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground"
                  data-testid="turn-step"
                  :data-status="step.stepStatus"
                >
                  <Workflow class="size-4" aria-hidden="true" />
                  <span
                    >Step
                    <span class="font-medium text-foreground">{{
                      step.stepName
                    }}</span></span
                  >
                  <template v-if="step.runName"
                    ><span aria-hidden="true">·</span
                    ><RouterLink
                      v-if="step.runRef"
                      :to="view.pathOf(`pipelines/${step.runRef}`)"
                      class="text-primary underline-offset-2 hover:underline"
                      data-testid="turn-step-run"
                      >{{ step.runName }}</RouterLink
                    ><span v-else>{{ step.runName }}</span></template
                  >
                  <span v-if="step.attempt !== null"
                    >· try {{ step.attempt }}</span
                  >
                  <span
                    :class="[
                      'inline-flex items-center gap-1',
                      step.stepStatus === 'ok'
                        ? 'text-success'
                        : 'text-destructive',
                    ]"
                    ><component
                      :is="step.stepStatus === 'ok' ? CircleCheck : CircleX"
                      class="size-3.5"
                      aria-hidden="true"
                    />{{ step.stepStatus === "ok" ? "ok" : "failed" }}</span
                  >
                </p>
                <h1
                  class="text-2xl font-semibold tracking-[-0.02em]"
                  data-testid="view-title"
                >
                  {{ title }}
                </h1>
                <p
                  v-if="summary.length > 0"
                  class="mt-1 tabular-nums"
                  data-testid="turn-summary"
                >
                  <template v-for="(p, i) in summary" :key="p.text"
                    ><span v-if="i > 0" class="text-muted-foreground"> · </span
                    ><span
                      :class="
                        p.tone === 'neutral'
                          ? 'text-muted-foreground'
                          : ['font-medium', TONE_TEXT[p.tone]]
                      "
                      >{{ p.text }}</span
                    ></template
                  >
                </p>
              </header>
              <TurnTimeline
                :turn="turn"
                :calls="calls"
                :missing="missing"
                :open-chunk="openChunk"
                :open-call="openCall"
                :text="text"
              />
            </div>
          </TurnThread>
        </template>
      </EnvironmentGate>
    </div>
  </QueryState>
</template>
