<script setup lang="ts">
/** One turn: its context as rows, its tools, the answer in a line, and the turns of its conversation. */
import { ChevronLeft } from "@lucide/vue";
import { z } from "zod";
import { isAbort, isNotFound } from "@/lib/errors";
import type { TurnSummary } from "#shared/agent-read";
import type { TurnText } from "#shared/turn-text";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import ConversationHeader from "@/components/views/ConversationHeader.vue";
import StoppedSignals from "@/components/views/StoppedSignals.vue";
import { formatDateTime } from "@/lib/format";
import { stoppedSignals } from "@/lib/signals";
import { callRows, lowNoRetrieval, summaryOf } from "@/lib/turn-view";
import { TONE_TEXT } from "@/lib/state-tone";
import TurnTabs from "@/components/views/TurnTabs.vue";
import TurnTimeline from "@/components/views/TurnTimeline.vue";
import ViewError from "@/components/views/ViewError.vue";

const view = await useEnvironmentView();
const route = useRoute();
const requestFetch = useRequestFetch();
const listQuery = useConversationsListQuery(view.environmentId);
const parsed = z.coerce
  .number()
  .int()
  .positive()
  .safeParse(route.params.turnId);
if (!parsed.success) {
  throw createError({
    statusCode: 404,
    statusMessage: "Turn not found",
    fatal: true,
  });
}
const eid = encodeURIComponent(view.environmentId);
const {
  data: detail,
  error,
  refresh,
} = await useFetch(`/api/environments/${eid}/turns/${parsed.data}`);
if (isNotFound(error.value)) {
  throw createError({
    statusCode: 404,
    statusMessage: "Turn not found",
    fatal: true,
  });
}
const turn = computed(() => detail.value ?? null);
/** The texts of the turn (ADR-014), loaded after the page: they never delay the turn. */
const { data: textData, error: textError } = useLazyFetch<TurnText>(
  `/api/environments/${eid}/turns/${parsed.data}/text`,
  { server: false },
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
 * A window of turns around the open one, for the tabs only. The totals, the previous and next
 * turn come from `turn.conversation`, so a failed request here leaves the header and the keys
 * right and only the tab strip empty.
 */
const { data: tabs } = await useAsyncData(
  // The turn count is in the key: a new turn in the conversation fetches the window again.
  `turn-tabs-${view.environmentId}-${parsed.data}-${detail.value?.conversation?.turnCount ?? 0}`,
  async (): Promise<TurnSummary[]> => {
    try {
      return await requestFetch<TurnSummary[]>(
        `/api/environments/${eid}/turns/${parsed.data}/neighbours`,
      );
    } catch {
      return [];
    }
  },
);

const title = computed(() => {
  const t = turn.value;
  if (t === null) return "Turn";
  const label = `Turn ${t.seq ?? t.id}`;
  return t.startedAt === null
    ? label
    : `${label} · ${formatDateTime(t.startedAt)}`;
});
useHead({ title: () => `${title.value} · ctxflow` });
/** Stopped signals the turn surface needs: one warning, what the server computed stays. */
const stopped = computed(() =>
  stoppedSignals(view.caps.value, ["S3", "S4", "S5", "S7"]),
);
const missing = computed(() => ({
  tools: view.missing(["S3"]),
  retrieval: view.missing(["S4"]),
  usage: view.missing(["S7"]),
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
        usageProvisional:
          turn.value.usage !== null &&
          turn.value.usage.assessments > 0 &&
          !turn.value.usage.complete,
      }),
);
/** Deep links: `?chunk=<ref>` opens a chunk row, `?call=<id>` a tool row. */
const openChunk = computed(() => queryString(route.query.chunk));
const openCall = computed(() => {
  const n = Number(queryString(route.query.call));
  return Number.isInteger(n) && n > 0 ? n : null;
});
function queryString(v: unknown): string | null {
  return typeof v === "string" && v !== "" ? v : null;
}
</script>

<template>
  <div class="mx-auto max-w-5xl pb-16">
    <NuxtLink
      :to="{ path: view.pathOf('conversations'), query: listQuery }"
      class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
      data-testid="back-to-conversations"
    >
      <ChevronLeft class="size-4" /> Conversations
    </NuxtLink>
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
          :trace-id="turn.traceId"
          :turn-count="turn.conversation?.turnCount ?? 1"
          :started-at="turn.conversation?.startedAt ?? turn.startedAt"
          :ended-at="turn.conversation?.endedAt ?? turn.endedAt"
          :omissions-by-kind="
            turn.conversation?.omissionsByKind ?? turn.omissionsByKind
          "
        />
        <TurnTabs
          v-if="turn.conversation && turn.conversation.turnCount > 1"
          class="mt-3"
          :turns="tabs ?? []"
          :current-id="turn.id"
          :prev-id="turn.conversation.prevTurnId"
          :next-id="turn.conversation.nextTurnId"
          :position="turn.conversation.position"
          :turn-count="turn.conversation.turnCount"
          :turn-to="(id) => view.pathOf(`turns/${id}`)"
        />
        <StoppedSignals :signals="stopped" class="mt-3" />
        <div :key="turn.id" class="mt-6 flex flex-col gap-6">
          <header>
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
      </template>
    </EnvironmentGate>
  </div>
</template>
