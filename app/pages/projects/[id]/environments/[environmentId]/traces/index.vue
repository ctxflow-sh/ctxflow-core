<script setup lang="ts">
import type { SpanPage, TracePage } from "#shared/trace-read";
import {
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
import { Skeleton } from "@/components/ui/skeleton";
import TraceExplorerFilters from "@/components/traces/TraceExplorerFilters.vue";
import TraceList from "@/components/traces/TraceList.vue";
import SpanList from "@/components/traces/SpanList.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { formatDateTime } from "@/lib/format";
import { errorCode, errorStatus } from "@/lib/errors";

const view = await useEnvironmentView();
useHead({ title: () => `Traces · ${view.environment.name} · ctxflow` });
const route = useRoute();
const router = useRouter();
const param = useQueryParam();
const pager = useUrlCursor("cursor");
const base = view.pathOf("traces");
const eid = encodeURIComponent(view.environmentId);
const tab = computed(() => (param("tab") === "spans" ? "spans" : "traces"));
const stringQuery = computed<Record<string, string>>(() =>
  Object.fromEntries(
    Object.entries(route.query).flatMap(([k, v]) =>
      typeof v === "string" ? [[k, v]] : [],
    ),
  ),
);
const MAX_WINDOW = 31 * 86400000;
const dateError = ref("");
const dateNotice = ref(false);
const normalizationReady = ref(false);
onMounted(async () => {
  await normalizeUrl();
  normalizationReady.value = true;
});
const queryKeys = [
  "q",
  "service",
  "status",
  "from",
  "to",
  "sort",
  "limit",
  "cursor",
] as const;
function validWindow(
  from: string | undefined,
  to: string | undefined,
): boolean {
  const now = Date.now();
  const start = from ? Date.parse(from) : now - 86400000;
  const end = to ? Date.parse(to) : now;
  return (
    Number.isFinite(start) &&
    Number.isFinite(end) &&
    end > start &&
    end - start <= MAX_WINDOW
  );
}
function validSortOrFilter(
  key: (typeof queryKeys)[number],
  value: string,
  tab: string | undefined,
) {
  const schema =
    key === "sort" && tab === "spans"
      ? spansQuerySchema.shape.sort
      : tracesQuerySchema.shape[key];
  return schema.safeParse(value).success;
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
  for (const key of ["from", "to"] as const) {
    if (raw[key] !== undefined && !next[key]) dateNotice.value = true;
  }
  if ((next.from || next.to) && !validWindow(next.from, next.to)) {
    delete next.from;
    delete next.to;
    changedBinding = true;
    dateNotice.value = true;
  }
  return { next, changedBinding };
}
function canonicalize(): Record<string, string> {
  const raw = stringQuery.value;
  const result = canonicalFilters(raw);
  const next = result.next;
  let changedBinding = result.changedBinding;
  if (next.sort === "newest") delete next.sort;
  if (next.limit === "25") delete next.limit;
  if (raw.tab === "spans") next.tab = "spans";
  else if (raw.tab !== undefined && raw.tab !== "traces") changedBinding = true;
  const from = raw.windowFrom;
  const to = raw.windowTo;
  const pinsValid =
    from &&
    to &&
    tracesQuerySchema.shape.from.safeParse(from).success &&
    tracesQuerySchema.shape.to.safeParse(to).success &&
    validWindow(from, to) &&
    (!next.from || Date.parse(next.from) === Date.parse(from)) &&
    (!next.to || Date.parse(next.to) === Date.parse(to));
  if (pinsValid && !changedBinding) {
    next.windowFrom = from;
    next.windowTo = to;
  } else if (from || to) changedBinding = true;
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
await normalizeUrl();
const validQuery = computed<Record<string, string>>(() => {
  const q = stringQuery.value;
  return Object.fromEntries(
    queryKeys.flatMap((key) => (q[key] ? [[key, q[key]]] : [])),
  );
});
const draft = ref({ q: "", service: "", status: "", from: "", to: "" });
function localDate(value: string | undefined): string {
  if (!value) return "";
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return "";
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000)
    .toISOString()
    .slice(0, 16);
}
function syncDraft() {
  const q = validQuery.value;
  draft.value = {
    q: q.q ?? "",
    service: q.service ?? "",
    status: q.status ?? "",
    from: localDate(q.from),
    to: localDate(q.to),
  };
}
syncDraft();
const sheetOpen = ref(false);
function replaceQuery(next: Record<string, string>) {
  void router.push({ query: next });
}
function apply() {
  const from = draft.value.from ? new Date(draft.value.from) : null;
  const to = draft.value.to ? new Date(draft.value.to) : null;
  if (
    (from && !Number.isFinite(from.getTime())) ||
    (to && !Number.isFinite(to.getTime())) ||
    !validWindow(from?.toISOString(), to?.toISOString())
  ) {
    dateError.value =
      "Choose a received range where the end is after the start and within 31 days.";
    return;
  }
  dateError.value = "";
  dateNotice.value = false;
  const next: Record<string, string> = {
    ...validQuery.value,
    ...(tab.value === "spans" ? { tab: "spans" } : {}),
  };
  delete next.cursor;
  for (const key of ["q", "service", "status", "from", "to"] as const) {
    const v = draft.value[key].trim();
    Reflect.deleteProperty(next, key);
    if (!v) continue;
    if (key === "from") next[key] = from!.toISOString();
    else if (key === "to") next[key] = to!.toISOString();
    else next[key] = v;
  }
  sheetOpen.value = false;
  replaceQuery(next);
}
function reset() {
  dateError.value = "";
  dateNotice.value = false;
  sheetOpen.value = false;
  replaceQuery(tab.value === "spans" ? { tab: "spans" } : {});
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
const query = computed<Record<string, string | undefined>>(() => ({
  ...validQuery.value,
  from: stringQuery.value.windowFrom ?? validQuery.value.from,
  to: stringQuery.value.windowTo ?? validQuery.value.to,
}));
const url = computed(() => `/api/environments/${eid}/${tab.value}`);
const {
  data: page,
  error,
  status,
  refresh,
} = await useFetch<TracePage | SpanPage>(url, { query, watch: false });
const requestSignature = computed(() =>
  JSON.stringify([tab.value, query.value]),
);
const loadedSignature = ref(requestSignature.value);
const pageReady = computed(
  () =>
    status.value !== "pending" &&
    loadedSignature.value === requestSignature.value,
);
watch(
  () => route.fullPath,
  async () => {
    if (route.path !== base) return;
    if (await normalizeUrl()) return;
    syncDraft();
    dateError.value = "";
    const requestedSignature = requestSignature.value;
    await refresh();
    if (!error.value && requestSignature.value === requestedSignature)
      loadedSignature.value = requestedSignature;
  },
);
function older() {
  if (!pageReady.value || !page.value?.nextCursor) return;
  const trail = stringQuery.value.cursor_trail
    ? stringQuery.value.cursor_trail.split(",")
    : [];
  trail.push(pager.cursor.value ?? "");
  replaceQuery({
    ...stringQuery.value,
    windowFrom: page.value.window.from,
    windowTo: page.value.window.to,
    cursor: page.value.nextCursor,
    cursor_trail: trail.join(","),
  });
}
function refreshPage() {
  const q = stringQuery.value;
  if (!q.from && !q.to && (q.windowFrom || q.windowTo || q.cursor)) {
    const next = { ...q };
    delete next.windowFrom;
    delete next.windowTo;
    delete next.cursor;
    delete next.cursor_trail;
    replaceQuery(next);
  } else void refresh();
}
const traceRows = computed(() =>
  (page.value?.items ?? []).filter((item) => "spanNames" in item),
);
const spanRows = computed(() =>
  (page.value?.items ?? []).filter((item) => "spanRef" in item),
);
const filtered = computed(() =>
  ["q", "service", "status", "from", "to"].some((k) =>
    Boolean(validQuery.value[k]),
  ),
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
  <div class="mx-auto min-w-0 max-w-6xl space-y-4" data-testid="trace-explorer">
    <ViewHeader title="Traces" />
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
            @change="change('sort', ($event.target as HTMLSelectElement).value)"
          >
            <option
              v-for="option in sortOptions"
              :key="option.value"
              :value="option.value"
            >
              {{ option.label }}
            </option>
          </select></label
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
            <option v-for="n in [10, 25, 50, 100]" :key="n" :value="String(n)">
              {{ n }}
            </option>
          </select></label
        >
      </div>
    </div>
    <p
      v-if="dateNotice && normalizationReady"
      role="alert"
      class="text-sm text-warning"
    >
      Invalid received dates were reset to the default window.
    </p>
    <p
      v-if="dateError"
      role="alert"
      data-testid="trace-filter-error"
      class="text-sm text-destructive"
    >
      {{ dateError }}
    </p>
    <p v-if="page" class="text-sm text-muted-foreground">
      {{
        `Received ${formatDateTime(page.window.from)} – ${formatDateTime(page.window.to)}`
      }}
    </p>
    <Alert
      v-if="page?.indexing.state === 'building'"
      status="warning"
      data-testid="trace-indexing"
      ><AlertTitle>Older telemetry is not indexed yet</AlertTitle
      ><AlertDescription
        >It appears here after the operator rebuilds the span
        index.</AlertDescription
      ></Alert
    >
    <template v-if="status === 'pending' && !page"
      ><Skeleton class="h-16 w-full" /><Skeleton class="h-16 w-full" /><Skeleton
        class="h-16 w-full"
    /></template>
    <template v-else-if="error"
      ><p
        v-if="errorCode(error) === 'sort_window_too_long'"
        class="text-sm text-destructive"
        data-testid="trace-sort-window-error"
      >
        This sort needs a received window of at most 1 day. Narrow the window or
        sort by newest.
      </p>
      <p
        v-else-if="errorStatus(error) === 503"
        class="text-sm text-destructive"
      >
        This view took too long. Narrow the received window and retry.
      </p>
      <ViewError what="the telemetry" @retry="refresh()"
    /></template>
    <template v-else-if="page && page.items.length"
      ><TraceList
        v-if="tab === 'traces'"
        :rows="traceRows"
        :base="base"
        :query="stringQuery"
        :sort="query.sort ?? 'newest'"
        @sort="change('sort', $event)" /><SpanList
        v-else
        :rows="spanRows"
        :base="base"
        :query="stringQuery"
        :sort="query.sort ?? 'newest'"
        @sort="change('sort', $event)" /><PaginationBar
        :shown="page.items.length"
        :noun="tab"
        :order="order"
        :has-newer="pageReady && pager.hasNewer.value"
        :has-older="page.nextCursor !== null && pageReady"
        @newer="pager.newer()"
        @older="older"
    /></template>
    <div
      v-else
      class="rounded-lg border border-dashed p-10 text-center text-sm"
    >
      <p>
        No {{ tab }}
        {{ filtered ? "match these filters" : "received in this window" }}
      </p>
      <Button v-if="filtered" variant="link" @click="reset"
        >Reset filters</Button
      >
    </div>
  </div>
</template>
