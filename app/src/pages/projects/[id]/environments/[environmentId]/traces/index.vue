<script setup lang="ts">
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { ref, computed, watch, onMounted } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useQueryParam } from "@/composables/useQueryParam";
import { useUrlCursor } from "@/composables/useUrlCursor";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { useViewLoading } from "@/composables/useViewLoading";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useTitle } from "@vueuse/core";
import type { SpanPage, TracePage } from "#shared/trace-read";
import {
  INDEXED_SORTS,
  LONG_WINDOW_SORT_HINT,
  MAX_TRACE_WINDOW_MS,
  MAX_UNINDEXED_SORT_WINDOW_MS,
  tracesQuerySchema,
  spansQuerySchema,
  TRACE_SORT_OPTIONS,
  SPAN_SORT_OPTIONS,
} from "#shared/trace-read";
import { Button } from "@/components/ui/button";
import { Alert, AlertTitle, AlertDescription } from "@/components/ui/alert";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet";
import TraceExplorerFilters from "@/components/traces/TraceExplorerFilters.vue";
import TraceList from "@/components/traces/TraceList.vue";
import SpanList from "@/components/traces/SpanList.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { formatDateTime } from "@/lib/format";
import { errorCode, errorStatus } from "@/lib/errors";
import { orpc } from "@/lib/orpc";

const view = useEnvironmentView();
useTitle(() => `Traces · ${view.environmentName.value} · ctxflow`);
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
] as const;
function validSortOrFilter(
  key: (typeof queryKeys)[number],
  value: string,
  tab: string | undefined,
) {
  const schema =
    key === "sort" && tab === "spans"
      ? spansQuerySchema.shape.sort
      : tracesQuerySchema.shape[key];
  // The URL holds text; `limit` is a number in the contract.
  return schema.safeParse(key === "limit" ? Number(value) : value).success;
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
  return { next, changedBinding };
}
/** The window a cursor was issued for, when the URL pins it and it is a valid one. */
function pinnedWindow(
  raw: Record<string, string>,
): { from: string; to: string } | null {
  const from = raw.windowFrom;
  const to = raw.windowTo;
  return from &&
    to &&
    tracesQuerySchema.shape.from.safeParse(from).success &&
    tracesQuerySchema.shape.to.safeParse(to).success &&
    Date.parse(to) > Date.parse(from)
    ? { from, to }
    : null;
}
function canonicalize(): Record<string, string> {
  const raw = stringQuery.value;
  const result = canonicalFilters(raw);
  const next = { ...result.next, ...rangeParams(raw) };
  let changedBinding = result.changedBinding;
  if (next.sort === "newest") delete next.sort;
  if (next.limit === "25") delete next.limit;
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
function sameQuery(
  a: Record<string, string>,
  b: Record<string, string>,
): boolean {
  return (
    JSON.stringify(Object.entries(a).sort()) ===
    JSON.stringify(Object.entries(b).sort())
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
/** The valid filters of the URL and the range params: what a filter change keeps. */
const validQuery = computed<Record<string, string>>(() => {
  const q = stringQuery.value;
  return Object.fromEntries(
    [...queryKeys, "range", "from", "to"].flatMap((key) =>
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
    ...(tab.value === "spans" ? { tab: "spans" } : {}),
  });
}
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
  const schema = value === "spans" ? spansQuerySchema : tracesQuerySchema;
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
const windowTooLong = computed(() => windowMs.value > MAX_TRACE_WINDOW_MS);
/** Sorts that no index serves are refused for a window longer than this: their options wait for a shorter range. */
const longForSort = computed(
  () => windowMs.value > MAX_UNINDEXED_SORT_WINDOW_MS,
);
const reads = useViewReads("Traces", view);
/** The query of the URL as the contract takes it; a URL that is not valid yet reads nothing (it is being normalized). */
const readQuery = computed(() => ({
  ...query.value,
  limit:
    query.value.limit === undefined ? undefined : Number(query.value.limit),
}));
const traceInput = computed(() => tracesQuerySchema.safeParse(readQuery.value));
const spanInput = computed(() => spansQuerySchema.safeParse(readQuery.value));
// Only the open tab reads: the other has its own read.
const traceRead = useWindowRead<TracePage>(reads, {
  query: () =>
    orpc.envActivity.traces.list.queryOptions({
      input: {
        environmentId: view.environmentId,
        ...(traceInput.value.success ? traceInput.value.data : {}),
      },
    }),
  enabled: () =>
    tab.value === "traces" && !windowTooLong.value && traceInput.value.success,
});
const spanRead = useWindowRead<SpanPage>(reads, {
  query: () =>
    orpc.envReads.spans.queryOptions({
      input: {
        environmentId: view.environmentId,
        ...(spanInput.value.success ? spanInput.value.data : {}),
      },
    }),
  enabled: () =>
    tab.value === "spans" && !windowTooLong.value && spanInput.value.success,
});
const page = computed<TracePage | SpanPage | null | undefined>(() =>
  tab.value === "spans" ? spanRead.data.value : traceRead.data.value,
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
const filtered = computed(() =>
  ["q", "service", "status"].some((k) => Boolean(validQuery.value[k])),
);
const sortOptions = computed(() =>
  tab.value === "spans" ? SPAN_SORT_OPTIONS : TRACE_SORT_OPTIONS,
);
const order = computed(
  () =>
    sortOptions.value.find(
      (option) => option.value === (query.value.sort ?? "newest"),
    )?.label ?? "",
);
</script>
<template>
  <EnvironmentBoundary :env="view">
    <div
      class="mx-auto min-w-0 max-w-6xl space-y-4"
      data-testid="trace-explorer"
    >
      <RangePicker
        :preset="view.rangePreset.value"
        :range="view.range.value"
        v-bind="loading.picker.value"
        @select="view.setRange"
        @apply="view.setCustomRange"
      />
      <ViewHeader title="Traces" />
      <EnvironmentGate
        :state="view.state.value"
        :loading="loading"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="view.recheck"
      >
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div
            class="inline-flex rounded-lg bg-muted p-1"
            role="tablist"
            aria-label="Telemetry type"
          >
            <button
              v-for="t in ['traces', 'spans']"
              :key="t"
              type="button"
              role="tab"
              :aria-selected="tab === t"
              :data-testid="`trace-tab-${t}`"
              class="rounded-md px-4 py-1.5 text-sm capitalize focus-visible:ring-[3px] focus-visible:ring-ring/50"
              :class="
                tab === t
                  ? 'bg-background font-medium shadow-sm'
                  : 'text-muted-foreground'
              "
              @click="switchTab(t)"
            >
              {{ t }}
            </button>
          </div>
          <Button
            variant="outline"
            size="sm"
            data-testid="trace-refresh"
            @click="refreshPage()"
            >Refresh</Button
          >
        </div>
        <div class="rounded-lg border bg-card p-4">
          <TraceExplorerFilters
            v-if="!sheetOpen"
            v-model="draft"
            class="max-lg:hidden"
            @apply="apply"
            @reset="reset"
          />
          <Sheet v-model:open="sheetOpen"
            ><SheetTrigger as-child
              ><Button
                variant="outline"
                class="lg:hidden"
                data-testid="trace-filters-open"
                >Filters</Button
              ></SheetTrigger
            ><SheetContent
              side="bottom"
              class="max-h-[85dvh] overflow-y-auto rounded-t-2xl"
              data-testid="trace-filters-sheet"
              ><SheetHeader
                ><SheetTitle>Filters</SheetTitle
                ><SheetDescription
                  >Filter received telemetry.</SheetDescription
                ></SheetHeader
              >
              <div class="px-4 pb-6">
                <TraceExplorerFilters
                  v-model="draft"
                  @apply="apply"
                  @reset="reset"
                /></div></SheetContent
          ></Sheet>
          <div class="mt-4 flex flex-wrap items-end gap-3">
            <label class="space-y-1 text-sm"
              ><span class="block">Sort</span
              ><select
                :value="query.sort ?? 'newest'"
                class="h-9 max-w-full rounded-md border border-input bg-background px-3 focus-visible:ring-[3px] focus-visible:ring-ring/50"
                data-testid="trace-sort"
                @change="
                  change('sort', ($event.target as HTMLSelectElement).value)
                "
              >
                <option
                  v-for="option in sortOptions"
                  :key="option.value"
                  :value="option.value"
                  :disabled="
                    longForSort && !INDEXED_SORTS.includes(option.value)
                  "
                >
                  {{ option.label }}
                </option>
              </select></label
            ><span
              v-if="longForSort"
              class="pb-2 text-xs text-muted-foreground"
              data-testid="trace-sort-hint"
              >{{ LONG_WINDOW_SORT_HINT }}</span
            ><label class="space-y-1 text-sm"
              ><span class="block">Rows per page</span
              ><select
                :value="query.limit ?? '25'"
                class="h-9 rounded-md border border-input bg-background px-3 focus-visible:ring-[3px] focus-visible:ring-ring/50"
                data-testid="trace-limit"
                @change="
                  change('limit', ($event.target as HTMLSelectElement).value)
                "
              >
                <option
                  v-for="n in [10, 25, 50, 100]"
                  :key="n"
                  :value="String(n)"
                >
                  {{ n }}
                </option>
              </select></label
            >
          </div>
        </div>
        <p
          v-if="dateNotice !== '' && normalizationReady"
          role="alert"
          class="text-sm text-warning"
        >
          The received range in the link {{ dateNotice }} and was reset to the
          default range.
        </p>
        <p
          v-if="page && !error && !windowTooLong"
          class="text-sm text-muted-foreground"
        >
          {{
            `Received ${formatDateTime(page.window.from)} – ${formatDateTime(page.window.to)}`
          }}
        </p>
        <Alert
          v-if="!windowTooLong && page?.indexing.state === 'building'"
          status="warning"
          data-testid="trace-indexing"
          ><AlertTitle>Older telemetry is not indexed yet</AlertTitle
          ><AlertDescription
            >It appears here after the operator rebuilds the span
            index.</AlertDescription
          ></Alert
        >
        <p
          v-if="windowTooLong"
          class="text-sm text-destructive"
          data-testid="trace-window-error"
        >
          This range is longer than the explorer reads. Pick a range of at most
          {{ MAX_WINDOW_DAYS }} days.
        </p>
        <template v-else-if="error"
          ><p
            v-if="errorCode(error) === 'sort_window_too_long'"
            class="text-sm text-destructive"
            data-testid="trace-sort-window-error"
          >
            This sort needs a received range of at most 1 day. Pick a range of
            one day or sort by newest.
          </p>
          <p
            v-else-if="errorStatus(error) === 503"
            class="text-sm text-destructive"
          >
            This view took too long. Pick a shorter range and retry.
          </p>
          <ViewError v-else what="the telemetry" @retry="refresh()"
        /></template>
        <template v-else-if="!page"
          ><ListSkeleton v-if="loading.skeleton.value"
        /></template>
        <BusyRegion v-else v-bind="loading.region.value"
          ><template v-if="page.items.length"
            ><TraceList
              v-if="tab === 'traces'"
              :rows="traceRows"
              :base="base"
              :query="stringQuery"
              :sort="query.sort ?? 'newest'"
              :long-window="longForSort"
              @sort="change('sort', $event)" /><SpanList
              v-else
              :rows="spanRows"
              :base="base"
              :query="stringQuery"
              :sort="query.sort ?? 'newest'"
              :long-window="longForSort"
              @sort="change('sort', $event)" /><PaginationBar
              :shown="page.items.length"
              :noun="tab"
              :order="order"
              :has-newer="pager.hasNewer.value"
              :has-older="page.nextCursor !== null"
              :busy="loading.busy.value"
              @newer="newer"
              @older="older"
          /></template>
          <div
            v-else
            class="rounded-lg border border-dashed p-10 text-center text-sm"
          >
            <p>
              No {{ tab }}
              {{ filtered ? "match these filters" : "received in this range" }}
            </p>
            <Button v-if="filtered" variant="link" @click="reset"
              >Reset filters</Button
            >
          </div></BusyRegion
        >
      </EnvironmentGate>
    </div>
  </EnvironmentBoundary>
</template>
