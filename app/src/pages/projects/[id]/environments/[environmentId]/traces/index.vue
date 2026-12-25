<script setup lang="ts">
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { z } from "zod";
import { ref, computed, watch, onMounted } from "vue";
import { useRoute, useRouter, type RouteLocationRaw } from "vue-router";
import { useTraceDetail } from "@/composables/useTraceDetail";
import { traceTo } from "@/lib/trace-links";
import { useQueryParam } from "@/composables/useQueryParam";
import { useUrlCursor } from "@/composables/useUrlCursor";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { useViewLoading } from "@/composables/useViewLoading";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useTitle } from "@vueuse/core";
import {
  INDEXED_SORTS,
  LONG_WINDOW_SORT_HINT,
  MAX_TRACE_WINDOW_MS,
  MAX_UNINDEXED_SORT_WINDOW_MS,
  TRACE_SORT_OPTIONS,
  SPAN_SORT_OPTIONS,
} from "#shared/trace-read";
import {
  zGetTraceQuery,
  zListSpansQuery,
  zListTracesQuery,
} from "@/generated/api/zod.gen";
import SendToQueue from "@/components/queues/SendToQueue.vue";
import type { TurnSelection } from "@/lib/queues";
import ScoreFilter from "@/components/scores/ScoreFilter.vue";
import SearchingOlder from "@/components/scores/SearchingOlder.vue";
import { useContinuedPage } from "@/composables/useContinuedPage";
import {
  SCORE_FILTER_KEYS,
  parseScoreFilter,
  scoreFilterQuery,
  type ScoreFilterValue,
} from "@/lib/scores";
import { listTraces } from "@/generated/api/sdk.gen";
import { Button } from "@/components/ui/button";
import { Alert, AlertTitle, AlertDescription } from "@/components/ui/alert";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import TraceDetailHeader from "@/components/traces/TraceDetailHeader.vue";
import TraceDetailPanel from "@/components/traces/TraceDetailPanel.vue";
import TraceExplorerFilters from "@/components/traces/TraceExplorerFilters.vue";
import TraceList from "@/components/traces/TraceList.vue";
import SpanList from "@/components/traces/SpanList.vue";
import { formatDateTime } from "@/lib/format";
import RangePicker from "@/components/app/RangePicker.vue";
import SelectField from "@/components/views/SelectField.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import SplitView from "@/components/views/SplitView.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { errorCode, errorStatus } from "@/lib/errors";
import {
  listSpansOptions,
  listTracesOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import type {
  TracePage,
  TraceSpanPage as SpanPage,
  TraceSpanSummary as SpanSummary,
  TraceSummary,
} from "@/generated/api/types.gen";

const view = useEnvironmentView({ anySpan: true });

const route = useRoute();
const router = useRouter();
const param = useQueryParam();
const pager = useUrlCursor("cursor");
const base = view.pathOf("traces");
const tab = computed(() => (param("tab") === "spans" ? "spans" : "traces"));
const stringQuery = computed<Record<string, string>>(() =>
  Object.fromEntries(
    Object.entries(route.query).flatMap(([k, v]) =>
      typeof v === "string" ? [[k, v]] : [],
    ),
  ),
);
/** Says why the range of the link was reset (empty: nothing to say). */
const dateNotice = ref("");
const normalizationReady = ref(false);
onMounted(async () => {
  await normalizeUrl();
  normalizationReady.value = true;
});
/** The filter params of the URL; the range (`range`, `from`, `to`) is the picker's and is kept apart. */
const queryKeys = [
  "q",
  "service",
  "status",
  "sort",
  "limit",
  "cursor",
  ...SCORE_FILTER_KEYS,
] as const;
const NUMERIC: readonly string[] = ["limit", "scoreMin", "scoreMax"];
function validSortOrFilter(
  key: (typeof queryKeys)[number],
  value: string,
  tab: string | undefined,
) {
  const schema =
    key === "sort" && tab === "spans"
      ? zListSpansQuery.shape.sort
      : zListTracesQuery.shape[key];
  // The URL holds text; some params are numbers in the contract.
  return schema.safeParse(NUMERIC.includes(key) ? Number(value) : value)
    .success;
}
/** The range params that stay in the URL: a preset, or a pair of bounds the picker accepts (else both go, with a notice). */
function rangeParams(raw: Record<string, string>): Record<string, string> {
  const { from, to, range } = raw;
  const kept: Record<string, string> = range === undefined ? {} : { range };
  if (from === undefined && to === undefined) return kept;
  if (from !== undefined && to !== undefined) {
    if (view.rangePreset.value === "custom") return { from, to };
    dateNotice.value = "was not valid";
  } else dateNotice.value = "was incomplete";
  return kept;
}
function canonicalFilters(raw: Record<string, string>) {
  const next: Record<string, string> = {};
  let changedBinding = false;
  for (const key of queryKeys) {
    const value = raw[key];
    const valid = value && validSortOrFilter(key, value, raw.tab);
    if (
      valid &&
      !(key === "limit" && !["10", "25", "50", "100"].includes(value))
    )
      next[key] = value;
    else if (value !== undefined && key !== "cursor") changedBinding = true;
  }
  // The other score params mean nothing without their field.
  if (next.scoreFieldId === undefined)
    for (const key of SCORE_FILTER_KEYS) Reflect.deleteProperty(next, key);
  return { next, changedBinding };
}
/** A time in the URL: ISO 8601, with a `Z` or an offset (the API takes both; the generated schema allows `Z` only). */
const URL_TIME = z.iso.datetime({ offset: true });
/** The window a cursor was issued for, when the URL pins it and it is a valid one. */
function pinnedWindow(
  raw: Record<string, string>,
): { from: string; to: string } | null {
  const from = raw.windowFrom;
  const to = raw.windowTo;
  return from &&
    to &&
    URL_TIME.safeParse(from).success &&
    URL_TIME.safeParse(to).success &&
    Date.parse(to) > Date.parse(from)
    ? { from, to }
    : null;
}
/** Longest `trace` param kept: a ref is 22 characters; a longer one names nothing. */
const MAX_TRACE_PARAM = 64;
/** The `trace` (and its `span`) of the URL when they can name one: a span without a trace goes. */
function openedParams(raw: Record<string, string>): Record<string, string> {
  if (!raw.trace || raw.trace.length > MAX_TRACE_PARAM) return {};
  const span = zGetTraceQuery.shape.span.safeParse(raw.span || undefined);
  return {
    trace: raw.trace,
    ...(span.success && span.data ? { span: span.data } : {}),
  };
}
function canonicalize(): Record<string, string> {
  const raw = stringQuery.value;
  const result = canonicalFilters(raw);
  const next = { ...result.next, ...rangeParams(raw) };
  let changedBinding = result.changedBinding;
  if (next.sort === "newest") delete next.sort;
  if (next.limit === "25") delete next.limit;
  Object.assign(next, openedParams(raw));
  if (raw.tab === "spans") next.tab = "spans";
  else if (raw.tab !== undefined && raw.tab !== "traces") changedBinding = true;
  const pins = pinnedWindow(raw);
  if (pins && next.cursor && !changedBinding) {
    next.windowFrom = pins.from;
    next.windowTo = pins.to;
  } else if (raw.windowFrom || raw.windowTo) changedBinding = true;
  if (changedBinding) delete next.cursor;
  else if (
    next.cursor &&
    raw.cursor_trail !== undefined &&
    raw.cursor_trail.length <= 10000
  )
    next.cursor_trail = raw.cursor_trail;
  return next;
}
/** Orders query entries as the default sort does: by the UTF-16 code units of their text. */
const byEntry = (a: [string, string], b: [string, string]): number => {
  const x = String(a);
  const y = String(b);
  if (x < y) return -1;
  return x > y ? 1 : 0;
};
function sameQuery(
  a: Record<string, string>,
  b: Record<string, string>,
): boolean {
  return (
    JSON.stringify(Object.entries(a).sort(byEntry)) ===
    JSON.stringify(Object.entries(b).sort(byEntry))
  );
}
async function normalizeUrl(): Promise<boolean> {
  const canonical = canonicalize();
  if (
    sameQuery(stringQuery.value, canonical) &&
    Object.keys(route.query).length === Object.keys(canonical).length
  )
    return false;
  await router.replace({ query: canonical });
  return true;
}
void normalizeUrl();
/** The valid filters of the URL, the range params and the open trace: what a filter change keeps. */
const validQuery = computed<Record<string, string>>(() => {
  const q = stringQuery.value;
  return Object.fromEntries(
    [...queryKeys, "range", "from", "to", "trace", "span"].flatMap((key) =>
      q[key] ? [[key, q[key]]] : [],
    ),
  );
});
const draft = ref({ q: "", service: "", status: "" });
function syncDraft() {
  const q = validQuery.value;
  draft.value = {
    q: q.q ?? "",
    service: q.service ?? "",
    status: q.status ?? "",
  };
}
syncDraft();
/** The filters of the URL as one string: the draft follows it. */
function filterKey(): string {
  const q = validQuery.value;
  return JSON.stringify([q.q, q.service, q.status]);
}
let syncedFilters = filterKey();
const sheetOpen = ref(false);
function replaceQuery(next: Record<string, string>) {
  void router.push({ query: next });
}
/** The range params of the URL: a filter change keeps the range of the page. */
function keptRange(): Record<string, string> {
  return Object.fromEntries(
    ["range", "from", "to"].flatMap((key) =>
      validQuery.value[key] ? [[key, validQuery.value[key]]] : [],
    ),
  );
}
/** The trace (and span) open in the split: a filter change keeps it. */
function openedTrace(): Record<string, string> {
  return Object.fromEntries(
    ["trace", "span"].flatMap((key) =>
      validQuery.value[key] ? [[key, validQuery.value[key]]] : [],
    ),
  );
}
function apply() {
  dateNotice.value = "";
  const next: Record<string, string> = {
    ...validQuery.value,
    ...(tab.value === "spans" ? { tab: "spans" } : {}),
  };
  delete next.cursor;
  for (const key of ["q", "service", "status"] as const) {
    const v = draft.value[key].trim();
    Reflect.deleteProperty(next, key);
    if (v) next[key] = v;
  }
  sheetOpen.value = false;
  replaceQuery(next);
}
function reset() {
  dateNotice.value = "";
  sheetOpen.value = false;
  replaceQuery({
    ...keptRange(),
    ...openedTrace(),
    ...(tab.value === "spans" ? { tab: "spans" } : {}),
  });
}
const scoreFilter = computed({
  get: () => parseScoreFilter((key) => validQuery.value[key] ?? ""),
  set: (filter: ScoreFilterValue | null) => {
    const next: Record<string, string> = { ...validQuery.value };
    delete next.cursor;
    for (const key of SCORE_FILTER_KEYS) Reflect.deleteProperty(next, key);
    sheetOpen.value = false;
    replaceQuery({ ...next, ...scoreFilterQuery(filter) });
  },
});
function change(key: string, value: string) {
  const next: Record<string, string> = {
    ...validQuery.value,
    ...(tab.value === "spans" ? { tab: "spans" } : {}),
  };
  delete next.cursor;
  if (
    (key === "sort" && value === "newest") ||
    (key === "limit" && value === "25")
  )
    Reflect.deleteProperty(next, key);
  else next[key] = value;
  replaceQuery(next);
}
function switchTab(value: string) {
  const next = { ...validQuery.value };
  delete next.cursor;
  if (value === "spans") next.tab = "spans";
  const schema = value === "spans" ? zListSpansQuery : zListTracesQuery;
  if (next.sort && !schema.shape.sort.safeParse(next.sort).success)
    delete next.sort;
  replaceQuery(next);
}
/**
 * The window of the requests: the range of the picker, or the one a cursor was issued for (a
 * cursor is bound to its window, so a reload on a later page keeps asking for it).
 */
const requestWindow = computed(() => {
  const pins = stringQuery.value.cursor
    ? pinnedWindow(stringQuery.value)
    : null;
  return pins ?? view.range.value;
});
const query = computed<Record<string, string | undefined>>(() => ({
  ...Object.fromEntries(
    queryKeys.flatMap((key) =>
      stringQuery.value[key] ? [[key, stringQuery.value[key]]] : [],
    ),
  ),
  ...requestWindow.value,
}));
/** The range is longer than the reads accept: nothing is asked, the page says so. */
const windowMs = computed(
  () =>
    Date.parse(requestWindow.value.to) - Date.parse(requestWindow.value.from),
);
const MAX_WINDOW_DAYS = Math.round(MAX_TRACE_WINDOW_MS / 86_400_000);
/** A cursor pinned a window other than the selector's (a reload or a shared link on a later page): the page says so. */
const pinnedWindowDiffers = computed(
  () =>
    Date.parse(requestWindow.value.from) !==
      Date.parse(view.range.value.from) ||
    Date.parse(requestWindow.value.to) !== Date.parse(view.range.value.to),
);
const windowTooLong = computed(() => windowMs.value > MAX_TRACE_WINDOW_MS);
/** Span sorts that no index serves are refused for a window longer than this: their options wait for a shorter range. Trace sorts take any window. */
const longForSort = computed(
  () => tab.value === "spans" && windowMs.value > MAX_UNINDEXED_SORT_WINDOW_MS,
);
const reads = useViewReads("Traces", view);
/** The query of the URL as the contract takes it; a URL that is not valid yet reads nothing (it is being normalized). */
const readQuery = computed(() => ({
  ...query.value,
  ...Object.fromEntries(
    NUMERIC.flatMap((key) =>
      query.value[key] === undefined ? [] : [[key, Number(query.value[key])]],
    ),
  ),
}));
const traceInput = computed(() => zListTracesQuery.safeParse(readQuery.value));
const spanInput = computed(() => zListSpansQuery.safeParse(readQuery.value));
// Only the open tab reads: the other has its own read.
const traceRead = useWindowRead(reads, {
  query: () =>
    listTracesOptions({
      path: { environmentId: view.environmentId },
      query: { ...(traceInput.value.success ? traceInput.value.data : {}) },
    }),
  enabled: () =>
    tab.value === "traces" && !windowTooLong.value && traceInput.value.success,
});
const spanRead = useWindowRead(reads, {
  query: () =>
    listSpansOptions({
      path: { environmentId: view.environmentId },
      query: { ...(spanInput.value.success ? spanInput.value.data : {}) },
    }),
  enabled: () =>
    tab.value === "spans" && !windowTooLong.value && spanInput.value.success,
});
/** A filtered page of traces with nothing on it yet is read on until it has some. */
const continued = useContinuedPage<TracePage>(traceRead.data, {
  key: () => JSON.stringify(readQuery.value),
  read: async (cursor, signal) =>
    (
      await listTraces({
        path: { environmentId: view.environmentId },
        query: {
          ...(traceInput.value.success ? traceInput.value.data : {}),
          cursor,
        },
        signal,
        throwOnError: true,
      })
    ).data,
});
const page = computed<TracePage | SpanPage | null | undefined>(() =>
  tab.value === "spans" ? spanRead.data.value : continued.page.value,
);
const searchingOlder = computed(
  () => tab.value === "traces" && continued.pending.value,
);
const error = computed(() =>
  tab.value === "spans" ? spanRead.error.value : traceRead.error.value,
);
const loading = useViewLoading(reads);
/** Asks the open tab again. */
const refresh = () =>
  tab.value === "spans" ? spanRead.refresh() : traceRead.refresh();
view.refreshWhenReady(refresh);
// A range picked on the page replaces the one of the link: its notice is over.
watch(view.rangeKey, () => {
  dateNotice.value = "";
});
watch(
  () => route.fullPath,
  async () => {
    if (route.path !== base) return;
    if (await normalizeUrl()) return;
    // Only a change of the filters of the URL resets the fields: a row or span click keeps what is typed.
    const key = filterKey();
    if (key === syncedFilters) return;
    syncedFilters = key;
    syncDraft();
  },
);
/** Moves to the page after this one, pinning the window the cursor is bound to. */
function older() {
  const current = page.value;
  if (!current?.nextCursor) return;
  const trail = stringQuery.value.cursor_trail
    ? stringQuery.value.cursor_trail.split(",")
    : [];
  trail.push(pager.cursor.value ?? "");
  replaceQuery({
    ...stringQuery.value,
    windowFrom: current.window.from,
    windowTo: current.window.to,
    cursor: current.nextCursor,
    cursor_trail: trail.join(","),
  });
}
/** Moves back to the page before this one; the newest page asks for the range of the picker again. */
function newer() {
  const trail = stringQuery.value.cursor_trail
    ? stringQuery.value.cursor_trail.split(",")
    : [];
  const previous = trail.pop();
  const next = { ...stringQuery.value };
  delete next.cursor;
  delete next.cursor_trail;
  if (previous) {
    next.cursor = previous;
    if (trail.length > 0) next.cursor_trail = trail.join(",");
  } else {
    delete next.windowFrom;
    delete next.windowTo;
  }
  replaceQuery(next);
}
/** Reads again up to now: a preset moves its end to the present; a custom range asks again. */
async function refreshPage() {
  const preset = view.rangePreset.value;
  const before = view.rangeKey.value;
  if (preset !== "custom") await view.setRange(preset);
  if (view.rangeKey.value === before) await refresh();
}
const traceRows = computed(() =>
  (page.value?.items ?? []).filter((item) => "spanNames" in item),
);
const spanRows = computed(() =>
  (page.value?.items ?? []).filter((item) => "spanRef" in item),
);
/** The filters in use on the open tab (spans have no score filter). */
const filterKeys = computed(() =>
  tab.value === "spans"
    ? ["q", "service", "status"]
    : ["q", "service", "status", "scoreFieldId"],
);
const filtered = computed(() =>
  filterKeys.value.some((k) => Boolean(validQuery.value[k])),
);
const sortOptions = computed(() =>
  tab.value === "spans" ? SPAN_SORT_OPTIONS : TRACE_SORT_OPTIONS,
);
/** Options of the Sort select: the sorts no index serves are disabled for a long range. */
const sortSelectOptions = computed(() =>
  sortOptions.value.map((option) => ({
    value: option.value,
    label: option.label,
    disabled: longForSort.value && !INDEXED_SORTS.includes(option.value),
  })),
);
/** What to tell next to the Sort select when the server did not order the whole range (traces only). */
const sortScopeNote = computed(() => {
  const scope =
    page.value && "sortScope" in page.value ? page.value.sortScope : undefined;
  if (scope?.limited && scope.truncated)
    return `Sorted among the newest traces this range allows reading, fewer than ${scope.among.toLocaleString("en-US")}.`;
  if (scope?.limited)
    return `Sorted among the newest ${scope.among.toLocaleString("en-US")} traces.`;
  if (scope?.truncated) return "Page cut short for this range. Use Next.";
  return undefined;
});
const LIMIT_OPTIONS = [10, 25, 50, 100].map((n) => ({
  value: String(n),
  label: String(n),
}));
const order = computed(
  () =>
    sortOptions.value.find(
      (option) => option.value === (query.value.sort ?? "newest"),
    )?.label ?? "",
);
/** Ref of the trace open in the split (`?trace=`), and of its selected span (`?span=`). */
const openTrace = computed(() => stringQuery.value.trace || undefined);
const openSpan = computed(() => stringQuery.value.span || undefined);
const detail = useTraceDetail(
  view,
  () => openTrace.value ?? "",
  () => openSpan.value,
);
useTitle(() => {
  const name = openTrace.value ? detail.data.value?.summary.name : undefined;
  const prefix = name ? `${name} · ` : "";
  return `${prefix}Traces · ${view.environmentName.value} · ctxflow`;
});
/** The query of the URL without the open trace and span. */
function withoutOpen(): Record<string, string> {
  return Object.fromEntries(
    Object.entries(stringQuery.value).filter(
      ([key]) => key !== "trace" && key !== "span",
    ),
  );
}
/** The explorer as it is now with another trace (and span) open; paging and filters stay. */
function withTrace(trace: string, span?: string): RouteLocationRaw {
  return {
    path: base,
    query: { ...withoutOpen(), ...traceTo(view.pathOf, trace, span).query },
  };
}
const traceRowTo = (row: TraceSummary) => withTrace(row.traceRef);
const spanRowTo = (row: SpanSummary) => withTrace(row.traceRef, row.spanRef);
/** Selects a span of the open trace; it replaces the entry, so Back leaves the trace, not each span. */
function selectSpan(spanRef: string) {
  void router.replace({ query: { ...stringQuery.value, span: spanRef } });
}
/** Closes the split: the query loses `trace` and `span`; the list stays as it is. */
function closeTrace() {
  void router.push({ query: withoutOpen() });
}
/** The filters of the list as the queues take them: they have no score filter. */
function queueSelection(): TurnSelection {
  const { q, service, status } = traceInput.value.data ?? {};
  return {
    traces: {
      ...requestWindow.value,
      ...(q === undefined ? {} : { q }),
      ...(service === undefined ? {} : { service }),
      ...(status === undefined ? {} : { status }),
    },
  };
}
const filterCount = computed(
  () => filterKeys.value.filter((k) => Boolean(validQuery.value[k])).length,
);
</script>

<template>
  <EnvironmentBoundary :env="view">
    <EdgePage workspace class="min-w-0" data-testid="trace-explorer">
      <RangePicker
        :preset="view.rangePreset.value"
        :range="view.range.value"
        v-bind="loading.picker.value"
        @select="view.setRange"
        @apply="view.setCustomRange"
      />
      <ViewHeader title="Traces">
        <SendToQueue
          v-if="tab === 'traces' && !windowTooLong"
          :project-id="view.projectId"
          :environment-id="view.environmentId"
          :selection="queueSelection"
          what="the traces that match the range and the filters"
          :blocked="scoreFilter !== null"
          describedby="queue-add-blocked"
        />
      </ViewHeader>
      <EnvironmentGate
        :state="view.state.value"
        :loading="loading"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="view.recheck"
      >
        <Toolbar
          v-model:open="sheetOpen"
          :active-count="filterCount"
          open-testid="trace-filters-open"
          sheet-testid="trace-filters-sheet"
        >
          <template #leading>
            <Tabs
              :model-value="tab"
              @update:model-value="switchTab(String($event))"
            >
              <TabsList variant="underline" aria-label="Telemetry type">
                <TabsTrigger
                  v-for="t in ['traces', 'spans']"
                  :key="t"
                  :value="t"
                  :data-testid="`trace-tab-${t}`"
                  class="capitalize"
                  >{{ t }}</TabsTrigger
                >
              </TabsList>
            </Tabs>
            <ScoreFilter
              v-if="tab === 'traces'"
              v-model="scoreFilter"
              :project-id="view.projectId"
            />
          </template>
          <template #filters="{ inSheet }">
            <TraceExplorerFilters
              v-model="draft"
              :in-sheet="inSheet"
              @apply="apply"
              @reset="reset"
            />
            <ScoreFilter
              v-if="tab === 'traces' && inSheet"
              v-model="scoreFilter"
              :project-id="view.projectId"
              in-sheet
            />
          </template>
          <template #trailing>
            <SelectField
              :model-value="query.sort ?? 'newest'"
              :options="sortSelectOptions"
              label="Sort"
              :hint="longForSort ? LONG_WINDOW_SORT_HINT : undefined"
              trigger-class="max-w-48"
              testid="trace-sort"
              hint-testid="trace-sort-hint"
              @update:model-value="change('sort', $event)"
            /><SelectField
              :model-value="query.limit ?? '25'"
              :options="LIMIT_OPTIONS"
              label="Rows"
              testid="trace-limit"
              @update:model-value="change('limit', $event)"
            /><Button
              variant="outline"
              size="sm"
              data-testid="trace-refresh"
              @click="refreshPage()"
              >Refresh</Button
            >
          </template>
        </Toolbar>
        <p
          v-if="tab === 'traces' && scoreFilter !== null"
          id="queue-add-blocked"
          class="border-b border-border px-3 py-1.5 text-xs text-muted-foreground"
          data-testid="queue-add-blocked"
        >
          "Send to queue" cannot take the score filter. Remove that filter to
          send these traces to a queue.
        </p>
        <SplitView
          :open="openTrace !== undefined"
          orientation="vertical"
          storage-key="ctxflow.traces-split"
          label="Trace"
          close-testid="back-to-traces"
          :initial-share="0.45"
          @close="closeTrace"
        >
          <template #detail-header>
            <TraceDetailHeader
              v-if="detail.data.value"
              :data="detail.data.value"
              :path-of="view.pathOf"
            />
            <span v-else class="text-muted-foreground">Trace</span>
          </template>
          <template #detail>
            <TraceDetailPanel
              :data="detail.data.value"
              :pending="
                view.pending.value ||
                (view.ready.value &&
                  !detail.invalidRef.value &&
                  detail.isPending.value)
              "
              :failure="view.error.value ?? detail.failure.value"
              :error="detail.error.value"
              :project-id="view.projectId"
              :environment-id="view.environmentId"
              :span="openSpan"
              @select="selectSpan"
              @retry="detail.error.value ? detail.refetch() : view.reload()"
            />
          </template>
          <template #list>
            <div class="flex min-h-full flex-col">
              <p
                v-if="dateNotice !== '' && normalizationReady"
                role="alert"
                class="px-3 py-2 text-sm text-warning"
              >
                The received range in the link {{ dateNotice }} and was reset to
                the default range.
              </p>
              <p
                v-if="page && !error && !windowTooLong && pinnedWindowDiffers"
                class="border-b border-border px-3 py-1.5 text-xs text-muted-foreground"
                data-testid="trace-pinned-window"
              >
                {{
                  `Received ${formatDateTime(page.window.from)} – ${formatDateTime(page.window.to)}`
                }}
              </p>
              <p
                v-if="sortScopeNote && !error && !windowTooLong"
                class="border-b border-border px-3 py-1.5 text-xs text-muted-foreground"
                data-testid="trace-sort-scope-note"
              >
                {{ sortScopeNote }}
              </p>
              <Alert
                v-if="!windowTooLong && page?.indexing.state === 'building'"
                status="warning"
                class="m-3 w-auto"
                data-testid="trace-indexing"
                ><AlertTitle>Older telemetry is not indexed yet</AlertTitle
                ><AlertDescription
                  >It appears here after the operator rebuilds the span
                  index.</AlertDescription
                ></Alert
              >
              <p
                v-if="windowTooLong"
                class="px-3 py-2 text-sm text-destructive"
                data-testid="trace-window-error"
              >
                This range is longer than the explorer reads. Pick a range of at
                most {{ MAX_WINDOW_DAYS }} days.
              </p>
              <template v-else-if="error"
                ><p
                  v-if="errorCode(error) === 'sort_window_too_long'"
                  class="px-3 py-2 text-sm text-destructive"
                  data-testid="trace-sort-window-error"
                >
                  This sort needs a received range of at most 1 day. Pick a
                  range of one day or sort by newest.
                </p>
                <p
                  v-else-if="errorStatus(error) === 503"
                  class="px-3 py-2 text-sm text-destructive"
                >
                  This view took too long. Pick a shorter range and retry.
                </p>
                <ViewError
                  v-else
                  class="m-3"
                  what="the telemetry"
                  @retry="refresh()"
              /></template>
              <template v-else-if="!page"
                ><ListSkeleton v-if="loading.skeleton.value" class="p-3"
              /></template>
              <BusyRegion
                v-else
                class="flex flex-1 flex-col"
                v-bind="loading.region.value"
                ><template v-if="searchingOlder"
                  ><SearchingOlder
                    noun="traces"
                    :searching="continued.searching.value"
                    :failed="continued.error.value !== null"
                    @stop="continued.stop()"
                    @resume="continued.resume()" /><PaginationBar
                    v-if="pager.hasNewer.value"
                    docked
                    class="mt-auto"
                    :shown="0"
                    noun="traces"
                    :order="order"
                    has-newer
                    :has-older="false"
                    @newer="newer" /></template
                ><template v-else-if="page.items.length"
                  ><TraceList
                    v-if="tab === 'traces'"
                    :rows="traceRows"
                    :row-to="traceRowTo"
                    :selected="openTrace"
                    :sort="query.sort ?? 'newest'"
                    :long-window="longForSort"
                    @sort="change('sort', $event)" /><SpanList
                    v-else
                    :rows="spanRows"
                    :row-to="spanRowTo"
                    :selected="openSpan"
                    :sort="query.sort ?? 'newest'"
                    :long-window="longForSort"
                    @sort="change('sort', $event)" /><PaginationBar
                    docked
                    class="sticky bottom-0 z-20 mt-auto"
                    :shown="page.items.length"
                    :noun="tab"
                    :order="order"
                    :has-newer="pager.hasNewer.value"
                    :has-older="page.nextCursor !== null"
                    :busy="loading.busy.value"
                    @newer="newer"
                    @older="older"
                /></template>
                <PanelEmpty v-else class="p-10 text-center text-foreground">
                  <p>
                    No {{ tab }}
                    {{
                      filtered
                        ? "match these filters"
                        : "received in this range"
                    }}
                  </p>
                  <Button v-if="filtered" variant="link" @click="reset"
                    >Reset filters</Button
                  >
                </PanelEmpty></BusyRegion
              >
            </div>
          </template>
        </SplitView>
      </EnvironmentGate>
    </EdgePage>
  </EnvironmentBoundary>
</template>
