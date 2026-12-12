<script setup lang="ts">
/** Conversations of an environment: filters (issue, user, agent, document, dates), keyset pagination and per-row issues. */
import type { ConversationSummary, IssueCounts } from "#shared/agent-read";
import { ISSUES, issueSlugOf } from "@/lib/issues";
import { instantOf, isDay, isoBound } from "@/lib/range";
import ConversationFilters from "@/components/views/ConversationFilters.vue";
import ConversationList from "@/components/views/ConversationList.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import PlainUnavailable from "@/components/views/PlainUnavailable.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import type { ConversationFilters as Filters } from "@/components/views/types";

const PAGE_SIZE = 20;

const view = await useEnvironmentView();
useHead({ title: () => `Conversations · ${view.environment.name} · ctxflow` });
const eid = encodeURIComponent(view.environmentId);

const route = useRoute();
const router = useRouter();
const listQuery = useConversationsListQuery(view.environmentId);

const param = useQueryParam();
/** Filters of the URL query. Without S2 the user filter is dropped. */
function fromQuery(): Filters {
  return {
    principalRef: view.has(["S2"]) ? param("user") : "",
    agentId: param("agent") !== "" ? param("agent") : null,
    from: param("from"),
    to: param("to"),
    dateMode: param("dateMode") === "active" ? "active" : "started",
    issue: issueSlugOf(param("issue")),
    document: param("document"),
  };
}
/** The URL query of a filter set (empty values left out); no cursor: a filter change starts at the newest page. */
function toQuery(f: Filters): Record<string, string> {
  const q: Record<string, string> = {};
  if (f.principalRef !== "") q.user = f.principalRef;
  if (f.agentId !== null) q.agent = f.agentId;
  if (f.from !== "") q.from = f.from;
  if (f.to !== "") q.to = f.to;
  if (f.dateMode !== "started") q.dateMode = f.dateMode;
  if (f.issue !== null) q.issue = f.issue;
  if (f.document !== "") q.document = f.document;
  return q;
}
/** The string params of the URL query: what the way back from a turn restores. */
function stringParams(): Record<string, string> {
  return Object.fromEntries(
    Object.entries(route.query).flatMap(([k, v]) =>
      typeof v === "string" ? [[k, v]] : [],
    ),
  );
}
/** Filters and cursor live in the URL query, so Back from a turn restores the list. */
const filters = ref<Filters>(fromQuery());
/** The user filter needs S2: without it the field is disabled, cleared and never sent. */
const userDisabled = computed(() => !view.has(["S2"]));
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
/** A filter change goes to the URL and drops the cursor (back to the newest page). */
watch(
  filters,
  (f) => {
    if (sameFilters(f, fromQuery())) return;
    void router.replace({ query: toQuery(f) });
  },
  { deep: true },
);
// Without S2 a `?user=` of the URL is dropped from it too.
if (userDisabled.value && param("user") !== "") {
  void router.replace({
    query: Object.fromEntries(
      Object.entries(route.query).filter(([k]) => k !== "user"),
    ),
  });
}

/**
 * `from` / `to` of the API. The inputs hold inclusive days (`to` is exclusive there, so a day
 * becomes the start of the next); a full ISO time (a link from Usage) goes as it is.
 */
const range = computed(() => {
  const { from, to } = filters.value;
  const isBound = (v: string): boolean => isDay(v) || isoBound(v) !== undefined;
  const fromIso = instantOf(from, "from");
  const toIso = instantOf(to, "to");
  // A bound that is not a real day or time, or a start after the end, is not applied.
  const bad =
    (from !== "" && !isBound(from)) ||
    (to !== "" && !isBound(to)) ||
    (from !== "" && to !== "" && Date.parse(fromIso) >= Date.parse(toIso));
  return bad
    ? { invalid: true as const }
    : {
        from: from === "" ? undefined : fromIso,
        to: to === "" ? undefined : toIso,
        invalid: false as const,
      };
});

/** The agents seen in the range of the page: the options of the agent filter. */
const agentsQuery = computed(() => ({
  from: range.value.invalid ? undefined : range.value.from,
  to: range.value.invalid ? undefined : range.value.to,
}));
const { data: agents } = await useFetch(`/api/environments/${eid}/agents`, {
  query: agentsQuery,
  default: () => [],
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
  from: range.value.invalid ? undefined : range.value.from,
  to: range.value.invalid ? undefined : range.value.to,
  dateMode: filters.value.dateMode,
  document: filters.value.document === "" ? undefined : filters.value.document,
}));
const query = computed(() => ({
  ...sliceQuery.value,
  limit: PAGE_SIZE,
  cursor: cursor.value,
  kind:
    filters.value.issue === null ? undefined : ISSUES[filters.value.issue].kind,
}));
const {
  data: page,
  error,
  refresh,
} = await useFetch(`/api/environments/${eid}/conversations`, { query });
const {
  data: issueCounts,
  error: countsError,
  refresh: refreshCounts,
} = await useFetch<IssueCounts>(
  `/api/environments/${eid}/conversations/issue-counts`,
  { query: sliceQuery },
);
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

/** The filters other than the issue chip: what "Only <issue>" drops. */
const otherFilters = computed(
  () =>
    filters.value.principalRef !== "" ||
    filters.value.agentId !== null ||
    filters.value.from !== "" ||
    filters.value.to !== "" ||
    filters.value.document !== "",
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
    signals.includes("S2") ? "user" : null,
    signals.some((s) => s !== "S2") ? "some issues" : null,
  ].filter((p) => p !== null);
});
const missing = computed(() => view.missing(["S2", "S3", "S4"]));
/** The count line says "0 conversations" only for a list that loaded and was filtered: not under an error, a not-measured state or an empty environment. */
const showPagination = computed(
  () =>
    !error.value &&
    !(issueSpec.value && issueUnavailable.value) &&
    (rows.value.length > 0 ||
      ((filtered.value || pager.hasNewer.value) &&
        missingIdentity.value.length === 0)),
);
const missingIdentity = computed(() => view.missing(["S2"]));
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader title="Conversations" />
    <EnvironmentGate
      :state="view.state.value"
      :caps="view.caps.value"
      :keys-href="view.keysHref"
      :keys="view.keys.value"
      @check="recheck"
    >
      <PlainUnavailable
        v-if="missing.length > 0"
        class="mb-4"
        :text="`Not measured here: ${missingParts.join(' and ')}.`"
        label="what is not measured"
        testid="unavailable-conversation-columns"
        :missing="missing"
      />
      <ConversationFilters
        v-model="filters"
        :issue-counts="issueCounts ?? null"
        :agents="agents"
        :disabled="{ user: userDisabled }"
      />
      <p
        v-if="range.invalid"
        class="mb-3 text-sm text-destructive"
        data-testid="conversations-range-invalid"
      >
        The dates are not valid (or the start is after the end): they are not
        applied.
      </p>
      <ViewError
        v-if="countsError"
        class="mb-3"
        what="the issue counts"
        @retry="refreshCounts()"
      />
      <ViewError v-if="error" what="the conversations" @retry="refresh()" />
      <PlainUnavailable
        v-else-if="issueSpec && issueUnavailable"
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
      <PlainUnavailable
        v-else-if="missingIdentity.length > 0"
        text="Conversations are not measured here. The agent does not say which user and conversation each call belongs to."
        label="conversations"
        testid="unavailable-conversations"
        :missing="missingIdentity"
      />
      <p
        v-else-if="!filtered"
        class="rounded-lg border border-dashed border-border p-10 text-center text-sm text-muted-foreground"
        data-testid="conversations-none"
      >
        No conversations yet in this environment.
      </p>
      <div
        v-else
        class="flex flex-col items-center gap-2 rounded-lg border border-dashed border-border px-6 py-12 text-center"
        data-testid="conversations-no-match"
      >
        <p class="text-sm">
          No conversation
          {{
            issueSpec === null
              ? "matches these filters"
              : `with ${issueSpec.label.toLowerCase()} for these filters`
          }}.
        </p>
        <div class="flex flex-wrap justify-center gap-4 text-sm">
          <NuxtLink
            v-if="otherFilters && filters.issue !== null"
            :to="{ query: { issue: filters.issue } }"
            class="text-primary underline-offset-2 hover:underline"
            data-testid="no-match-widen"
            >Only {{ issueSpec?.label.toLowerCase() }}</NuxtLink
          >
          <NuxtLink
            :to="{ query: {} }"
            class="text-primary underline-offset-2 hover:underline"
            data-testid="no-match-clear"
            >Clear filters</NuxtLink
          >
        </div>
      </div>
      <PaginationBar
        v-if="showPagination"
        noun="conversations"
        :shown="rows.length"
        :has-newer="pager.hasNewer.value"
        :has-older="nextCursor !== null"
        @newer="newerPage"
        @older="older"
      />
    </EnvironmentGate>
  </div>
</template>
