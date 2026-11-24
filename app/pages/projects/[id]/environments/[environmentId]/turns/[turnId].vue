<script setup lang="ts">
/** Timeline of one turn: retrieval with chunks, tool calls, the answer, and the omissions with their evidence. */
import { ChevronLeft } from "@lucide/vue";
import { z } from "zod";
import { isAbort, isNotFound } from "@/lib/errors";
import type { Page, TurnSummary } from "#shared/agent-read";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import OmissionList from "@/components/views/OmissionList.vue";
import StoppedSignals from "@/components/views/StoppedSignals.vue";
import { OMISSION_CATALOG, OMISSION_KINDS } from "#shared/omissions";
import { stoppedSignals } from "@/lib/signals";
import TurnHeader from "@/components/views/TurnHeader.vue";
import TurnTabs from "@/components/views/TurnTabs.vue";
import TurnTimeline from "@/components/views/TurnTimeline.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";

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

/** Turns of the conversation, followed page by page; the open turn is always among them. */
const { data: siblings } = await useAsyncData(
  `turn-tabs-${view.environmentId}-${parsed.data}`,
  async (): Promise<TurnSummary[]> => {
    const open = detail.value;
    if (open === null || open === undefined || open.conversationId === null) {
      return [];
    }
    const all: TurnSummary[] = [];
    let cursor: string | undefined;
    try {
      for (let i = 0; i < TABS_MAX_PAGES; i++) {
        const page: Page<TurnSummary> = await requestFetch(
          `/api/environments/${eid}/conversations/${open.conversationId}/turns`,
          { query: { limit: TABS_PAGE, cursor } },
        );
        all.push(...page.items);
        if (page.nextCursor === null) break;
        cursor = page.nextCursor;
      }
    } catch {
      // The tabs are a convenience: without them the turn still shows.
    }
    return all.some((t) => t.id === open.id) ? all : [...all, open];
  },
);
const turns = computed(() => siblings.value ?? []);

const title = computed(() => {
  const t = turn.value;
  if (t === null) return "Turn";
  const label = `Turn ${t.seq ?? t.id}`;
  return t.conversationKey === null
    ? label
    : `${label} of ${t.conversationKey}`;
});
useHead({ title: () => `${title.value} · ctxflow` });
/** Stopped signals the turn surface needs: one warning, what the server computed stays. */
const stopped = computed(() =>
  stoppedSignals(view.caps.value, [
    "S3",
    "S4",
    "S5",
    "S7",
    ...new Set(OMISSION_KINDS.flatMap((k) => OMISSION_CATALOG[k].requires)),
  ]),
);
const missing = computed(() => ({
  tools: view.missing(["S3"]),
  retrieval: view.missing(["S4"]),
  usage: view.missing(["S7"]),
  metadata: view.missing(["S5"]),
}));
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <NuxtLink
      :to="{ path: view.pathOf('conversations'), query: listQuery }"
      class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
      data-testid="back-to-conversations"
    >
      <ChevronLeft class="size-4" /> Conversations
    </NuxtLink>
    <ViewHeader
      :eyebrow="`Observe · ${view.environment.slug}`"
      :title="title"
      description="What the agent retrieved, which tools it called and how the answer relates to the context."
    />
    <EnvironmentGate
      :state="view.state.value"
      :caps="view.caps.value"
      :keys-href="view.keysHref"
      :keys="view.keys.value"
      @check="view.recheck"
    >
      <ViewError v-if="failed" what="the turn" @retry="refresh()" />
      <template v-else-if="turn">
        <TurnTabs
          v-if="turns.length > 1"
          :turns="turns"
          :current-id="turn.id"
          :turn-to="(t) => view.pathOf(`turns/${t.id}`)"
        />
        <TurnHeader :turn="turn" class="mb-4" />
        <StoppedSignals :signals="stopped" class="mb-6" />
        <div class="grid gap-8 lg:grid-cols-[minmax(0,1fr)_22rem]">
          <TurnTimeline :turn="turn" :missing="missing" grouped />
          <aside
            class="lg:sticky lg:top-6 lg:self-start"
            data-testid="turn-omissions"
          >
            <h2
              class="mb-3 font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
            >
              Omissions in this turn
            </h2>
            <OmissionList
              :omissions="turn.omissions"
              :unavailable="turn.unavailableOmissions"
              :caps="view.caps.value"
            />
          </aside>
        </div>
      </template>
    </EnvironmentGate>
  </div>
</template>
