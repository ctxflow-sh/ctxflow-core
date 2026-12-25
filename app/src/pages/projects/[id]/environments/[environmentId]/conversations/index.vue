<script setup lang="ts">
/** Conversations of an environment: the range of the page and filters (issue, user, agent, prompt, document), keyset pagination and per-row issues. */
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import { useMediaQuery, useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import { ISSUES, issueSlugOf } from "@/lib/issues";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import ConversationFilters from "@/components/views/ConversationFilters.vue";
import ConversationList from "@/components/views/ConversationList.vue";
import FilterChip from "@/components/views/FilterChip.vue";
import Panel from "@/components/views/Panel.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import PlainUnavailable from "@/components/views/PlainUnavailable.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import {
  activeFilterKeys,
  promptChips,
  removePromptChip,
  type ConversationFilters as Filters,
} from "@/components/views/types";
import { useConversationsListQuery } from "@/composables/useConversationsListQuery";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useQueryParam } from "@/composables/useQueryParam";
import { useUrlCursor } from "@/composables/useUrlCursor";
import { useViewLoading } from "@/composables/useViewLoading";
import { useIssueCounts } from "@/composables/useIssueCounts";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import {
  listConversationsOptions,
  listEnvironmentAgentsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import SendToQueue from "@/components/queues/SendToQueue.vue";
import type { TurnSelection } from "@/lib/queues";
import ScoreFilter from "@/components/scores/ScoreFilter.vue";
import SearchingOlder from "@/components/scores/SearchingOlder.vue";
import { useContinuedPage } from "@/composables/useContinuedPage";
import {
  parseScoreFilter,
  scoreFilterParams,
  scoreFilterQuery,
} from "@/lib/scores";
import { listConversations } from "@/generated/api/sdk.gen";
import type {
  AnalyticsConversationPageBody as ConversationPage,
  AnalyticsConversationSummaryBody as ConversationSummary,
} from "@/generated/api/types.gen";

const PAGE_SIZE = 20;

const view = useEnvironmentView();
/** From the width where the toolbar shows its filters in the row; below it the sheet has the chips. */
const wide = useMediaQuery("(min-width: 768px)");
useTitle(() => `Conversations · ${view.environmentName.value} · ctxflow`);

const route = useRoute();
const router = useRouter();
const listQuery = useConversationsListQuery(view.environmentId);

const param = useQueryParam();
/** Filters of the URL query. Without end-user identity the user filter is dropped. */
function fromQuery(): Filters {
  return {
    principalRef: userDisabled.value ? "" : param("user"),
    agentId: param("agent") !== "" ? param("agent") : null,
    dateMode: param("dateMode") === "active" ? "active" : "started",
    issue: issueSlugOf(param("issue")),
    document: param("document"),
    score: parseScoreFilter(param),
    prompt: param("prompt"),
    promptVersion:
      param("prompt") === "" ? null : versionOf(param("promptVersion")),
  };
}
/** A version of the URL; null for any, and for text that is not a version number. */
function versionOf(text: string): number | null {
  const version = /^[1-9]\d*$/.test(text) ? Number(text) : null;
  return version !== null && version <= 2_147_483_647 ? version : null;
}
/** The range params of the URL: a filter change keeps the range of the page. */
function rangeParams(): Record<string, string> {
  const q: Record<string, string> = {};
  for (const key of ["range", "from", "to"]) {
    const v = param(key);
    if (v !== "") q[key] = v;
  }
  return q;
}
/** The URL query of a filter set (empty values left out); no cursor: a filter change starts at the newest page. */
function toQuery(f: Filters): Record<string, string> {
  const q: Record<string, string> = rangeParams();
  if (f.principalRef !== "") q.user = f.principalRef;
  if (f.agentId !== null) q.agent = f.agentId;
  if (f.dateMode !== "started") q.dateMode = f.dateMode;
  if (f.issue !== null) q.issue = f.issue;
  if (f.document !== "") q.document = f.document;
  if (f.prompt !== "") q.prompt = f.prompt;
  if (f.promptVersion !== null) q.promptVersion = String(f.promptVersion);
  return { ...q, ...scoreFilterQuery(f.score) };
}
/** The string params of the URL query: what the way back from a turn restores. */
function stringParams(): Record<string, string> {
  return Object.fromEntries(
    Object.entries(route.query).flatMap(([k, v]) =>
      typeof v === "string" ? [[k, v]] : [],
    ),
  );
}
/** The user filter needs end-user identity: without it the field is disabled, cleared and never sent (known once the environment loaded). */
const userDisabled = computed(
  () => view.ready.value && !view.has(["identity"]),
);
/** Filters and cursor live in the URL query, so Back from a turn restores the list. */
const filters = ref<Filters>(fromQuery());
const sameFilters = (a: Filters, b: Filters): boolean =>
  JSON.stringify(toQuery(a)) === JSON.stringify(toQuery(b));
/** The URL is the source of truth: Back, Forward and links change the filters. */
watch(
  () => route.query,
  () => {
    listQuery.value = stringParams();
    const next = fromQuery();
    if (!sameFilters(next, filters.value)) filters.value = next;
  },
);
/**
 * A filter change goes to the URL and drops the cursor (back to the newest page). A change of the score
 * filter is a history entry of its own, so Back undoes it.
 */
watch(
  filters,
  (f) => {
    const shown = fromQuery();
    if (sameFilters(f, shown)) return;
    const scoreChanged =
      JSON.stringify(f.score) !== JSON.stringify(shown.score);
    void router[scoreChanged ? "push" : "replace"]({ query: toQuery(f) });
  },
  { deep: true },
);
// Without end-user identity a `?user=` of the URL is dropped from it too.
watch(
  userDisabled,
  (disabled) => {
    if (disabled && param("user") !== "") {
      void router.replace({
        query: Object.fromEntries(
          Object.entries(route.query).filter(([k]) => k !== "user"),
        ),
      });
    }
  },
  { immediate: true },
);

/** The agents seen in the range of the page: the options of the agent filter. */
const reads = useViewReads("Conversations", view);
const { data: agents } = useWindowRead(reads, {
  query: () =>
    listEnvironmentAgentsOptions({
      path: { environmentId: view.environmentId },
      query: { ...view.range.value },
    }),
  // The options of a filter: the list does not wait for them.
  secondary: true,
});

/** Cursor of the page shown; a filter change drops it (back to the newest page). */
const pager = useUrlCursor("cursor");
const cursor = pager.cursor;
listQuery.value = stringParams();
/** The filters the list and the issue counts share (the URL's `issue` is the API's `kind`, so not here). */
const sliceQuery = computed(() => ({
  user:
    userDisabled.value || filters.value.principalRef.trim() === ""
      ? undefined
      : filters.value.principalRef.trim(),
  agent: filters.value.agentId ?? undefined,
  ...view.range.value,
  dateMode: filters.value.dateMode,
  document: filters.value.document === "" ? undefined : filters.value.document,
  ...scoreFilterParams(filters.value.score),
}));
/** The list's query: the slice, its page size and the issue. */
const listParams = computed(() => ({
  limit: PAGE_SIZE,
  kind:
    filters.value.issue === null ? undefined : ISSUES[filters.value.issue].kind,
  ...sliceQuery.value,
  // Only the list takes the prompt: the issue counts and the queues have no such filter.
  promptName: filters.value.prompt === "" ? undefined : filters.value.prompt,
  promptVersion: filters.value.promptVersion ?? undefined,
}));
/** The filters of the list as the queues take them: they have no score filter and no prompt filter. */
function queueSelection(): TurnSelection {
  const { user, agent, document, dateMode, from, to } = sliceQuery.value;
  const { kind } = listParams.value;
  return {
    conversations: {
      from,
      to,
      dateMode,
      ...(user === undefined ? {} : { user }),
      ...(agent === undefined ? {} : { agent }),
      ...(document === undefined ? {} : { document }),
      ...(kind === undefined ? {} : { kind }),
    },
  };
}
const {
  data: firstPage,
  error,
  refresh,
} = useWindowRead(reads, {
  query: () =>
    listConversationsOptions({
      path: { environmentId: view.environmentId },
      query: { ...listParams.value, cursor: cursor.value },
    }),
});
/** A filtered page with nothing on it yet is read on until it has some. */
const continued = useContinuedPage<ConversationPage>(firstPage, {
  key: () => JSON.stringify([listParams.value, cursor.value]),
  read: async (next, signal) =>
    (
      await listConversations({
        path: { environmentId: view.environmentId },
        query: { ...listParams.value, cursor: next },
        signal,
        throwOnError: true,
      })
    ).data,
});
const page = continued.page;
const {
  data: issueCounts,
  error: countsError,
  refresh: refreshCounts,
} = useIssueCounts(reads, view.environmentId, sliceQuery);
const loading = useViewLoading(reads);
view.refreshWhenReady(refresh, refreshCounts);
const rows = computed<ConversationSummary[]>(() => page.value?.items ?? []);
const nextCursor = computed(() => page.value?.nextCursor ?? null);

function older(): void {
  if (nextCursor.value !== null) void pager.older(nextCursor.value);
}
function newerPage(): void {
  void pager.newer();
}
async function recheck(): Promise<void> {
  await view.recheck();
}

/** The filters in use that "Send to queue" cannot take, by name. */
const unqueueable = computed(() => [
  ...(filters.value.score === null ? [] : ["score"]),
  ...(filters.value.prompt === "" ? [] : ["prompt"]),
]);

/** The filters other than the issue chip: what "Only <issue>" drops. */
const otherFilters = computed(
  () =>
    filters.value.principalRef !== "" ||
    filters.value.agentId !== null ||
    filters.value.document !== "" ||
    filters.value.prompt !== "" ||
    filters.value.score !== null,
);
const filtered = computed(
  () => otherFilters.value || filters.value.issue !== null,
);
const issueSpec = computed(() =>
  filters.value.issue === null ? null : ISSUES[filters.value.issue],
);
/** The chosen issue when the environment cannot compute it: says why instead of "no conversation". */
const issueUnavailable = computed(() => {
  const spec = issueSpec.value;
  if (spec === null) return null;
  const kinds =
    page.value?.omissionKindsUnavailable ??
    issueCounts.value?.unavailable ??
    [];
  return kinds.find((u) => u.kind === spec.kind) ?? null;
});
/** What the columns banner says is missing, in words: the user, the issues. */
const missingParts = computed(() => {
  const signals = missing.value.map((m) => m.signal);
  return [
    signals.includes("identity") ? "user" : null,
    signals.some((s) => s !== "identity") ? "some issues" : null,
  ].filter((p) => p !== null);
});
const missing = computed(() =>
  view.missing(["identity", "tools", "retrieval-ids"]),
);
/** The count line says "0 conversations" only for a list that loaded and was filtered: not under an error, a not-measured state or an empty environment. */
const showPagination = computed(
  () =>
    !error.value &&
    page.value !== null &&
    page.value !== undefined &&
    !(issueSpec.value && issueUnavailable.value) &&
    !(continued.pending.value && !pager.hasNewer.value) &&
    (rows.value.length > 0 ||
      ((filtered.value || pager.hasNewer.value) &&
        missingIdentity.value.length === 0)),
);
const missingIdentity = computed(() => view.missing(["identity"]));
/** Filters in use, the issue chip included: the number on the Filters button below `md`. */
const activeFilters = computed(() => activeFilterKeys(filters.value).length);
</script>

<template>
  <EnvironmentBoundary :env="view">
    <EdgePage workspace>
      <RangePicker
        :preset="view.rangePreset.value"
        :range="view.range.value"
        v-bind="loading.picker.value"
        @select="view.setRange"
        @apply="view.setCustomRange"
      />
      <ViewHeader title="Conversations">
        <SendToQueue
          :project-id="view.projectId"
          :environment-id="view.environmentId"
          :selection="queueSelection"
          what="the turns of the conversations that match the range and the filters"
          :blocked="unqueueable.length > 0"
          describedby="queue-add-blocked"
        />
      </ViewHeader>
      <EnvironmentGate
        :state="view.state.value"
        :loading="loading"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="recheck"
      >
        <PlainUnavailable
          v-if="missing.length > 0"
          class="mx-3 mt-3"
          :text="`Not measured here: ${missingParts.join(' and ')}.`"
          label="what is not measured"
          testid="unavailable-conversation-columns"
          :missing="missing"
        />
        <Toolbar :active-count="activeFilters">
          <template #leading>
            <ScoreFilter v-model="filters.score" :project-id="view.projectId" />
            <!-- At the start of the row, as the score chip: a chip must show without scrolling. -->
            <template v-if="wide">
              <FilterChip
                v-for="c in promptChips(filters)"
                :key="c.key"
                :label="c.label"
                :testid="`filter-chip-${c.key}`"
                @remove="removePromptChip(filters, c.key)"
              />
            </template>
          </template>
          <template #filters="{ inSheet }">
            <ConversationFilters
              v-model="filters"
              :issue-counts="issueCounts ?? null"
              :agents="agents ?? []"
              :disabled="{ user: userDisabled }"
              :project-id="view.projectId"
              :in-sheet="inSheet"
            />
          </template>
        </Toolbar>
        <p
          v-if="unqueueable.length > 0"
          id="queue-add-blocked"
          class="border-b border-border px-3 py-1.5 text-xs text-muted-foreground"
          data-testid="queue-add-blocked"
        >
          "Send to queue" cannot take the {{ unqueueable.join(" or the ") }}
          filter. Remove
          {{ unqueueable.length > 1 ? "those filters" : "that filter" }} to send
          these turns to a queue.
        </p>
        <ViewError
          v-if="countsError"
          class="mx-3 mt-3"
          what="the issue counts"
          @retry="refreshCounts()"
        />
        <ViewError
          v-if="error"
          class="m-3"
          what="the conversations"
          @retry="refresh()"
        />
        <template v-else-if="page === null || page === undefined">
          <ListSkeleton v-if="loading.skeleton.value" class="p-3" />
        </template>
        <BusyRegion
          v-else
          class="flex min-h-0 flex-1 flex-col"
          v-bind="loading.region.value"
        >
          <Panel scroll>
            <PlainUnavailable
              v-if="issueSpec && issueUnavailable"
              class="m-3"
              :text="`${issueSpec.label} is not measured here. It needs ${issueSpec.needs}.`"
              :label="issueSpec.label"
              :reason="issueUnavailable.reason"
              :unlocked-by="issueUnavailable.unlockedBy"
              testid="unavailable-issue"
            />
            <ConversationList
              v-else-if="rows.length > 0"
              :rows="rows"
              :row-to="(r) => view.pathOf(`conversations/${r.ref}`)"
            />
            <SearchingOlder
              v-else-if="continued.pending.value"
              noun="conversations"
              :searching="continued.searching.value"
              :failed="continued.error.value !== null"
              @stop="continued.stop()"
              @resume="continued.resume()"
            />
            <PlainUnavailable
              v-else-if="missingIdentity.length > 0"
              class="m-3"
              text="Conversations are not measured here. The agent does not say which user and conversation each call belongs to."
              label="conversations"
              testid="unavailable-conversations"
              :missing="missingIdentity"
            />
            <PanelEmpty
              v-else-if="!filtered"
              class="p-10 text-center"
              data-testid="conversations-none"
            >
              No conversations yet in this environment.
            </PanelEmpty>
            <PanelEmpty
              v-else
              class="flex flex-col items-center gap-2 px-6 py-12 text-center"
              data-testid="conversations-no-match"
            >
              <p class="text-sm text-foreground">
                No conversation
                {{
                  issueSpec === null
                    ? "matches these filters"
                    : `with ${issueSpec.label.toLowerCase()} for these filters`
                }}
                in this range.
              </p>
              <div class="flex flex-wrap justify-center gap-4 text-sm">
                <RouterLink
                  v-if="otherFilters && filters.issue !== null"
                  :to="{ query: { ...rangeParams(), issue: filters.issue } }"
                  class="text-primary underline-offset-2 hover:underline"
                  data-testid="no-match-widen"
                  >Only {{ issueSpec?.label.toLowerCase() }}</RouterLink
                >
                <RouterLink
                  :to="{ query: rangeParams() }"
                  class="text-primary underline-offset-2 hover:underline"
                  data-testid="no-match-clear"
                  >Clear filters</RouterLink
                >
              </div>
            </PanelEmpty>
          </Panel>
          <PaginationBar
            v-if="showPagination"
            docked
            noun="conversations"
            :shown="rows.length"
            :has-newer="pager.hasNewer.value"
            :has-older="!continued.pending.value && nextCursor !== null"
            :busy="loading.busy.value"
            @newer="newerPage"
            @older="older"
          />
        </BusyRegion>
      </EnvironmentGate>
    </EdgePage>
  </EnvironmentBoundary>
</template>
