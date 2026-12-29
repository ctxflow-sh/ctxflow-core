<script setup lang="ts">
/**
 * The turn itself and the panel under it, the two blocks of the conversation screen that are not the
 * list of turns. Above: the conversation strip, the turn (its context, tools and answer) and a row
 * of chips with what it read. Below, in a dock that resizes: the multifunction panel with the tabs
 * Timeline, Lineage and Detail. The selection (`panel`, `item`, `span`) lives in the URL.
 */

import { computed, nextTick, ref, watch } from "vue";
import { RouterLink, useRoute } from "vue-router";
import { useQuery } from "@tanstack/vue-query";
import { useMediaQuery, useTitle } from "@vueuse/core";
import { ChevronLeft, CircleCheck, CircleX, Workflow } from "@lucide/vue";
import { useNavOverride } from "@/composables/useShell";
import { useConversationsListQuery } from "@/composables/useConversationsListQuery";
import {
  pageFailure,
  useEnvironmentView,
} from "@/composables/useEnvironmentView";
import { useTurnDetail } from "@/composables/useTurnDetail";
import { useTurnSelection } from "@/composables/useTurnSelection";
import { isAbort } from "@/lib/errors";
import QueryState from "@/components/app/QueryState.vue";
import SendToQueue from "@/components/queues/SendToQueue.vue";
import TurnConversationHeader from "@/components/views/TurnConversationHeader.vue";
import ResizableDock from "@/components/views/ResizableDock.vue";
import StoppedSignals from "@/components/views/StoppedSignals.vue";
import TurnQa from "@/components/views/TurnQa.vue";
import TurnPanel from "@/components/views/TurnPanel.vue";
import TurnReadChips from "@/components/views/TurnReadChips.vue";
import TurnTimeline from "@/components/views/TurnTimeline.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { formatDateTime } from "@/lib/format";
import { turnLabel } from "#shared/display-name";
import { stoppedSignals } from "@/lib/signals";
import { callRows, callSpanRef } from "@/lib/turn-rows";
import { chipCalls, itemRows } from "@/lib/selection-trail";
import { lowNoRetrieval, summaryOf } from "@/lib/turn-summary";
import { TONE_TEXT } from "@/lib/state-tone";
import { getTurnTextOptions } from "@/generated/api/@tanstack/vue-query.gen";

const props = defineProps<{
  turnRef: string;
  /** Phone layout: the turn replaces the list, so a way back to the list is offered. */
  backToList?: boolean;
}>();
defineEmits<{ back: [] }>();

const PANEL_LABELS = {
  timeline: "Timeline",
  lineage: "Lineage",
  detail: "Detail",
} as const;

const view = useEnvironmentView();
const route = useRoute();
const listQuery = useConversationsListQuery(view.environmentId);
const selection = useTurnSelection();
const dock = ref<{ expand: () => void; root: HTMLElement | null } | null>(null);
const wide = useMediaQuery("(min-width: 1024px)");
/** Opens the panel if it was collapsed; below `lg` it sits under the whole turn, so it scrolls into view. */
async function reveal(scroll: boolean): Promise<void> {
  dock.value?.expand();
  if (scroll && !wide.value) {
    await nextTick();
    dock.value?.root?.scrollIntoView({ block: "start", behavior: "smooth" });
  }
}
// Every change of the selection (a chip, "Show chain", a tab, back/forward) shows the panel.
watch(
  // Strings, not the parsed item: navigation that leaves the selection alone does not reopen the panel.
  () => [
    selection.panel.value,
    String(route.query.item ?? ""),
    selection.span.value,
  ],
  () => void reveal(true),
);
// A deep link with a panel opens it; the dock exists only once the turn has loaded.
watch(dock, (d) => {
  if (d !== null && route.query.panel !== undefined) d.expand();
});
const {
  data: detail,
  error,
  isPending,
  refetch: refresh,
} = useTurnDetail(() => props.turnRef);
/** A turn that does not exist is a 404 of the whole page, like an unknown environment. */
const failure = pageFailure(view, error);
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
    ...getTurnTextOptions({
      path: { environmentId: view.environmentId, turnRef: props.turnRef },
    }),
    enabled: view.ready.value,
  })),
);
const text = computed(() => ({
  value: textError.value !== null ? null : (textData.value ?? undefined),
}));
const failed = computed(() => error.value !== null && !isAbort(error.value));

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
  stoppedSignals(view.caps.value, ["tools", "retrieval-ids", "item-metadata"]),
);
const missing = computed(() => ({
  tools: view.missing(["tools"]),
  retrieval: view.missing(["retrieval-ids"]),
  metadata: view.missing(["item-metadata"]),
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

/** Visible name of the item of the lineage panel, until the graph names it. */
const itemName = computed(() => {
  const picked = selection.item.value;
  if (picked === null || turn.value === null) return "the item";
  const row = itemRows(turn.value, calls.value)
    .filter((r) => callSpanRef(r) === picked.call)
    .flatMap((r) => r.chunks)
    .find((x) => x.item.rank === picked.rank);
  return row === undefined
    ? "the item"
    : [row.document, row.ordinal].filter((p) => p !== null).join(" · ");
});
</script>

<template>
  <QueryState
    :pending="view.pending.value || (view.ready.value && isPending)"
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
        <Skeleton class="h-24 w-full" />
      </div>
    </template>
    <ViewError v-if="failed" class="m-4" what="the turn" @retry="refresh()" />
    <div
      v-else-if="turn"
      class="flex min-h-0 min-w-0 flex-1 flex-col"
      data-testid="turn-blocks"
    >
      <ViewHeader :title="title" />
      <div
        class="flex shrink-0 items-center gap-3 border-b border-border px-3.5 py-1.5 text-sm"
      >
        <button
          v-if="backToList"
          type="button"
          class="inline-flex items-center gap-0.5 rounded-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
          data-testid="back-to-turns"
          @click="$emit('back')"
        >
          <ChevronLeft class="size-4" /> Turns
        </button>
        <RouterLink
          v-if="step"
          :to="
            view.pathOf(step.runRef ? `pipelines/${step.runRef}` : 'pipelines')
          "
          class="inline-flex items-center gap-0.5 text-muted-foreground hover:text-foreground"
          data-testid="back-to-run"
        >
          <ChevronLeft class="size-4" /> {{ step.runName ?? "Pipelines" }}
        </RouterLink>
        <RouterLink
          v-else
          :to="{ path: view.pathOf('conversations'), query: listQuery }"
          class="inline-flex items-center gap-0.5 text-muted-foreground hover:text-foreground"
          data-testid="back-to-conversations"
        >
          <ChevronLeft class="size-4" /> Conversations
        </RouterLink>
        <span class="ml-auto">
          <SendToQueue
            :key="turn.traceId"
            :project-id="view.projectId"
            :environment-id="view.environmentId"
            :selection="() => ({ traceIds: [turn?.traceId ?? ''] })"
            what="this turn"
          />
        </span>
      </div>
      <TurnConversationHeader :turn="turn" />
      <slot name="after-header" />
      <div
        :key="turn.id"
        class="flex min-h-0 flex-col lg:flex-1 lg:overflow-auto"
        data-testid="turn-body"
      >
        <StoppedSignals class="m-3.5 mb-0 shrink-0" :signals="stopped" />
        <TurnQa class="shrink-0" :text="text.value" />
        <header class="flex shrink-0 flex-col gap-1 px-3.5 pt-3">
          <p
            v-if="step"
            class="flex flex-wrap items-center gap-x-2 text-sm text-muted-foreground"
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
            <span v-if="step.attempt !== null">· try {{ step.attempt }}</span>
            <span
              :class="[
                'inline-flex items-center gap-1',
                step.stepStatus === 'ok' ? 'text-success' : 'text-destructive',
              ]"
              ><component
                :is="step.stepStatus === 'ok' ? CircleCheck : CircleX"
                class="size-3.5"
                aria-hidden="true"
              />{{ step.stepStatus === "ok" ? "ok" : "failed" }}</span
            >
          </p>
          <p
            v-if="summary.length > 0"
            class="text-sm tabular-nums"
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
        <TurnReadChips
          class="mt-2 border-t"
          :calls="chipCalls(turn, calls)"
          @item="selection.pickItem"
          @span="selection.pickSpan"
        />
        <TurnTimeline
          class="shrink-0"
          :turn="turn"
          :calls="calls"
          :missing="missing"
          :open-chunk="openChunk"
          :open-call="openCall"
          :text="text"
          @pick-item="selection.pickItem"
        />
      </div>
      <Tabs
        :model-value="selection.panel.value"
        class="contents"
        @update:model-value="selection.setPanel"
      >
        <ResizableDock
          ref="dock"
          storage-key="ctxflow.conversation-panel"
          label="Turn details"
        >
          <template #header>
            <TabsList variant="underline" class="h-9" aria-label="Turn details">
              <TabsTrigger
                v-for="(label, id) in PANEL_LABELS"
                :key="id"
                :value="id"
                :data-testid="`panel-tab-${id}`"
              >
                {{ label }}
              </TabsTrigger>
            </TabsList>
          </template>
          <TurnPanel
            :environment-id="view.environmentId"
            :turn="turn"
            :calls="calls"
            :missing="missing"
            :panel="selection.panel.value"
            :item="selection.item.value"
            :item-name="itemName"
            :span="selection.span.value"
            @pick-span="selection.pickSpan"
            @pick-item="selection.pickItem"
            @clear-item="selection.clearItem"
          />
        </ResizableDock>
      </Tabs>
    </div>
  </QueryState>
</template>
