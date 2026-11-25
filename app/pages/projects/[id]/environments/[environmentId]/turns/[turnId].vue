<script setup lang="ts">
/** One turn: its context as rows, its tools, the answer in a line, and the turns of its conversation. */
import { ChevronLeft } from "@lucide/vue";
import { z } from "zod";
import { isAbort, isNotFound } from "@/lib/errors";
import type { Page, TurnSummary } from "#shared/agent-read";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import ConversationHeader from "@/components/views/ConversationHeader.vue";
import StoppedSignals from "@/components/views/StoppedSignals.vue";
import { formatDateTime } from "@/lib/format";
import { stoppedSignals } from "@/lib/signals";
import { callRows, summaryOf } from "@/lib/turn-view";
import { TONE_TEXT } from "@/lib/state-tone";
import TurnTabs from "@/components/views/TurnTabs.vue";
import TurnTimeline from "@/components/views/TurnTimeline.vue";
import ViewError from "@/components/views/ViewError.vue";

/** Turns per request and requests at most, when listing the turns of the conversation for the tabs. */
const TABS_PAGE = 100;
const TABS_MAX_PAGES = 5;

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
const failed = computed(
  () =>
    error.value !== undefined && error.value !== null && !isAbort(error.value),
);

/** The turns of a conversation as the tabs know them; `complete` when the list is whole. */
interface Siblings {
  turns: TurnSummary[];
  complete: boolean;
}

/**
 * Turns of the conversation, followed page by page; the open turn is always among them. Keyed by
 * conversation: moving between its turns reuses the list while it holds the open turn.
 */
const { data: siblings } = await useAsyncData(
  `turn-tabs-${view.environmentId}-${detail.value?.conversationId ?? "none"}`,
  async (): Promise<Siblings> => {
    const open = detail.value;
    if (open === null || open === undefined || open.conversationId === null) {
      return { turns: [], complete: true };
    }
    const all: TurnSummary[] = [];
    let cursor: string | undefined;
    let complete = false;
    try {
      for (let i = 0; i < TABS_MAX_PAGES; i++) {
        const page: Page<TurnSummary> = await requestFetch(
          `/api/environments/${eid}/conversations/${open.conversationId}/turns`,
          { query: { limit: TABS_PAGE, cursor } },
        );
        all.push(...page.items);
        if (page.nextCursor === null) {
          complete = true;
          break;
        }
        cursor = page.nextCursor;
      }
    } catch {
      // The tabs are a convenience: without them the turn still shows.
    }
    return {
      turns: all.some((t) => t.id === open.id) ? all : [...all, open],
      complete,
    };
  },
  {
    getCachedData: (key, nuxtApp) => {
      const cached: Siblings | undefined = nuxtApp.payload.data[key];
      const open = detail.value;
      return cached?.complete === true &&
        open !== null &&
        open !== undefined &&
        cached.turns.some((t) => t.id === open.id)
        ? cached
        : undefined;
    },
  },
);
/** The turns of the conversation; a turn outside any conversation is its own list. */
const turns = computed<TurnSummary[]>(() => {
  const list = siblings.value?.turns ?? [];
  if (list.length > 0 || turn.value === null) return list;
  return [turn.value];
});
/** The list holds every turn of the conversation: only then are the header totals the total. */
const turnsComplete = computed(() => siblings.value?.complete ?? false);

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
          :turns="turns"
          :complete="turnsComplete"
        />
        <TurnTabs
          v-if="turns.length > 1"
          class="mt-3"
          :turns="turns"
          :current-id="turn.id"
          :turn-to="(t) => view.pathOf(`turns/${t.id}`)"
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
          />
        </div>
      </template>
    </EnvironmentGate>
  </div>
</template>
