<script setup lang="ts">
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useEventListener, useMediaQuery, useTitle } from "@vueuse/core";
import {
  computed,
  nextTick,
  onScopeDispose,
  ref,
  shallowRef,
  watch,
} from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import EdgePage from "@/components/app/EdgePage.vue";
import LedgerDetail from "@/components/ledger/LedgerDetail.vue";
import LedgerEnds from "@/components/ledger/LedgerEnds.vue";
import LedgerHashSearch from "@/components/ledger/LedgerHashSearch.vue";
import LedgerTimeline from "@/components/ledger/LedgerTimeline.vue";
import LedgerTable from "@/components/ledger/LedgerTable.vue";
import LedgerVerifyButton from "@/components/ledger/LedgerVerifyButton.vue";
import LedgerVerifyStatus from "@/components/ledger/LedgerVerifyStatus.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import SplitView from "@/components/views/SplitView.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useLedgerTimeline } from "@/composables/useLedgerTimeline";
import { useLedgerVerify } from "@/composables/useLedgerVerify";
import { viewEventRequest } from "@/composables/useVerifyWatcher";
import { useQueryParam } from "@/composables/useQueryParam";
import { useAfterDelay } from "@/composables/useAfterDelay";
import { useViewBusy } from "@/composables/useViewBusy";
import { useViewLoading } from "@/composables/useViewLoading";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { errorStatus } from "@/lib/errors";
import { parseSeq, withGaps } from "@/lib/ledger";
import { readableEventQuery } from "@/lib/ledger-reads";
import { isoBound } from "@/lib/range";
import {
  queryBounds,
  rangeLabel,
  type TimeWindow,
} from "@/lib/ledger-timeline";
import {
  findLedgerEventOptions,
  getEnvironmentSettingsOptions,
  listLedgerEventsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { LedgerEventsPageBody } from "@/generated/api/types.gen";

const view = useEnvironmentView();
const route = useRoute();
const router = useRouter();
const queryClient = useQueryClient();
const param = useQueryParam();
const reads = useViewReads("Ledger", view);
const loading = useViewLoading(reads);
// The verification of the chain: the button, the status row and the toasts of the layout share it.
const verify = useLedgerVerify({
  projectId: view.projectId,
  environmentId: view.environmentId,
});

/** Rows the page shows as placeholders: the first load, and a page change. */
const FIRST_PLACEHOLDERS = 6;
const PAGE_PLACEHOLDERS = 8;
/** From this width the detail has room next to the list and the head opens by itself. */
const wide = useMediaQuery("(min-width: 768px)");

// The event open in the detail (`?seq=`) and the page of the table (`?cursor=`).
const openSeq = computed(() => parseSeq(param("seq")));
const urlCursor = computed(() => param("cursor") || undefined);
/** The event the table page starts at when the link has no cursor: set by a link with `?seq=` and by opening an event the page lacks. */
const anchor = ref<number | null>(
  urlCursor.value === undefined ? openSeq.value : null,
);
/** The window a link carries (`?windowFrom=&windowTo=`, or `?window=all` for the whole chain, written next to the cursor of a windowed table); null without a valid one. */
function linkedWindow(): TimeWindow | null {
  const from = isoBound(param("windowFrom"));
  const to = isoBound(param("windowTo"));
  if (from === undefined || to === undefined) return null;
  const w = { from: Date.parse(from), to: Date.parse(to) };
  return w.from < w.to ? w : null;
}
const linked = urlCursor.value === undefined ? null : linkedWindow();
const linkedWhole = urlCursor.value !== undefined && param("window") === "all";
/** The key of a window: its read bounds ("" is the whole chain). A cursor belongs to one window. */
function windowKey(w: TimeWindow | null): string {
  if (w === null) return "";
  const { from, to } = queryBounds(w);
  return `${from}/${to}`;
}
/** The window the cursor of the link was made for. */
const cursorWindow = ref(windowKey(linked));
/** The window the table follows (the timeline window, narrower than the whole chain), as its read bounds. */
const followedWindow = ref<TimeWindow | null>(linked);
const tableBounds = computed(() =>
  followedWindow.value === null ? null : queryBounds(followedWindow.value),
);
const tableKey = computed(() => windowKey(followedWindow.value));
/** The cursor of the link, when it was made for the window the table follows now. */
const cursor = computed(() =>
  cursorWindow.value === tableKey.value ? urlCursor.value : undefined,
);

/**
 * What the table page asks for: the window of the timeline, then the cursor of the link, else the page that
 * starts at the anchor, else the newest page.
 */
function pageQuery(): {
  from?: string;
  to?: string;
  cursor?: string;
  at?: number;
} {
  const bounds = tableBounds.value ?? {};
  if (cursor.value !== undefined) return { ...bounds, cursor: cursor.value };
  return anchor.value === null ? bounds : { ...bounds, at: anchor.value };
}

const listRead = useWindowRead(reads, {
  query: () =>
    listLedgerEventsOptions({
      path: { environmentId: view.environmentId },
      query: pageQuery(),
    }),
});
const detailRead = useWindowRead(reads, {
  query: () => readableEventQuery(view.environmentId, openSeq.value ?? 0),
  enabled: () => openSeq.value !== null,
  // Apart from the table: a failed event read must not hold the page back.
  secondary: true,
});

// The chain-wide parts of the answer (head, floor, retention) stay on screen when a later read of the table
// fails, so the timeline and the ends line do not disappear with it.
const lastPage = shallowRef<LedgerEventsPageBody | null>(null);
watch(
  () => listRead.data.value,
  (data) => {
    if (data !== undefined && data !== null) lastPage.value = data;
  },
  { immediate: true },
);
const page = computed(() => listRead.data.value ?? lastPage.value);
const events = computed(() => listRead.data.value?.events ?? []);
/** The edge of the page the user came from: the first or last `seq` of that page, for the gap row between the two. */
const edge = ref<{
  cursor: string;
  seq: number;
  from: "newer" | "older";
} | null>(null);
/** The ends of the chain the table holds: all of them with the whole chain, else those the window reaches. */
const tableReach = computed(() =>
  followedWindow.value === null
    ? { oldest: true, newest: true }
    : timeline.reach(followedWindow.value),
);
const rows = computed(() => {
  const p = page.value;
  if (p === null) return [];
  const cameFrom = edge.value?.cursor === cursor.value ? edge.value : null;
  // The head page starts at the head; the oldest page ends at the floor when only a floor cut the chain.
  // Inside a window the newest and oldest pages end at the window, unless the window holds that end of the chain.
  const { oldest, newest } = tableReach.value;
  let above: number | null = null;
  if (p.newerCursor === null) above = newest ? p.head.seq + 1 : null;
  else if (cameFrom?.from === "older") above = cameFrom.seq;
  let below: number | null = null;
  if (p.olderCursor === null)
    below = oldest && p.retentionFrom === null ? (p.floor?.seq ?? 0) : null;
  else if (cameFrom?.from === "newer") below = cameFrom.seq;
  return withGaps(p.events, { above, below });
});
const empty = computed(
  () => page.value !== null && page.value.head.hash === null,
);
// The days of the retention are in the settings; without them the texts say "the retention".
const settings = useQuery(
  computed(() => ({
    ...getEnvironmentSettingsOptions({
      path: {
        projectId: view.projectId,
        environmentId: view.environmentId,
      },
    }),
    enabled: view.ready.value,
    retry: false,
  })),
);
const retentionDays = computed(
  () => settings.data.value?.ledgerRetentionDays ?? null,
);
/** A page is on its way over one already shown, or the window it follows is still moving. */
const paging = computed(
  () =>
    page.value !== null &&
    (listRead.status.value === "pending" || timeline.settling.value),
);
/** The window key the rows on screen were read for: a later window keeps these rows until its own page answers. */
const rowsKey = ref(tableKey.value);
watch(
  () => listRead.data.value,
  () => (rowsKey.value = tableKey.value),
  {
    flush: "sync",
  },
);
/** The rows on screen belong to the window the table follows now. */
const rowsCurrent = computed(() => rowsKey.value === tableKey.value);
/** The event the URL asks for is still being read: if it lies outside the window, the window will move to it. */
const awaitingOpen = computed(
  () =>
    anchor.value !== null &&
    openSeq.value !== null &&
    detailEvent.value === undefined &&
    !detailFailed.value,
);
/** The window has no readable event. */
const windowEmpty = computed(
  () =>
    tableBounds.value !== null &&
    !awaitingOpen.value &&
    page.value !== null &&
    events.value.length === 0 &&
    !paging.value &&
    listRead.status.value === "success",
);
// Like every loading part, the placeholder rows wait: a quick page shows none.
const pagingLate = useAfterDelay(() => paging.value);
const placeholder = computed(() => {
  if (page.value === null) return FIRST_PLACEHOLDERS;
  if (awaitingOpen.value && events.value.length === 0) return PAGE_PLACEHOLDERS;
  return pagingLate.value ? PAGE_PLACEHOLDERS : 0;
});
/** The event of the detail: undefined while it loads, null when it cannot be read. */
const detailEvent = computed(() => {
  const read = detailRead.data.value;
  return read !== null && read !== undefined && read.seq === openSeq.value
    ? read.event
    : undefined;
});
const detailFailed = computed(
  () => openSeq.value !== null && detailRead.error.value !== null,
);
/** When the open event was received, once its detail has been read. */
const detailTime = computed(() =>
  detailEvent.value === undefined || detailEvent.value === null
    ? null
    : Date.parse(detailEvent.value.receivedAt),
);
// When the event the last verification failed at was received: the overview marks that time.
const brokenRead = useWindowRead(reads, {
  query: () => readableEventQuery(view.environmentId, verify.brokenSeq ?? 0),
  enabled: () => verify.brokenSeq !== null,
  secondary: true,
});
const brokenTime = computed(() => {
  const read = brokenRead.data.value;
  return read !== null &&
    read !== undefined &&
    read.seq === verify.brokenSeq &&
    read.event !== null
    ? Date.parse(read.event.receivedAt)
    : null;
});
const timeline = useLedgerTimeline({
  reads,
  environmentId: view.environmentId,
  retentionFrom: () =>
    page.value === null ? undefined : page.value.retentionFrom,
  open: () =>
    detailEvent.value && detailTime.value !== null
      ? { seq: detailEvent.value.seq, time: detailTime.value }
      : null,
  linked: () => linked,
  linkedWhole: () => linkedWhole,
  fallback: () => {
    const first = events.value[0];
    return first === undefined ? null : Date.parse(first.receivedAt);
  },
});
// The timeline reads after the table (it starts from the table's first row), so the table follows its window here.
// A linked window holds until the timeline has placed its window.
watch(
  timeline.settled,
  (settled) => {
    if (settled !== null) followedWindow.value = timeline.tableWindow.value;
  },
  { immediate: true },
);
/** The wait of the timeline reads, after the shared delay: the lanes and the loading bar show it. */
const timelineLate = useAfterDelay(() => timeline.busy.value);
/** The window the card draws before the first one is known. */
const timelineWindow = computed(
  () => timeline.window.value ?? timeline.range.value ?? { from: 0, to: 1 },
);
const timelineRange = computed(
  () => timeline.range.value ?? { from: 0, to: 1 },
);
// The end of the range follows the clock at each read of the page and when the tab comes back.
watch(page, () => timeline.refreshEnd());
useEventListener(document, "visibilitychange", () => {
  if (document.visibilityState === "visible") timeline.refreshEnd();
});
// The window moved by the user shows the newest page of the new window; one moved to follow the open event
// (a recentre, the first window) shows the page that starts at that event.
/** The window the user asked for (the lanes, the brush, the keys): the table starts again at its newest page. */
function moveWindow(next: TimeWindow): void {
  anchor.value = null;
  if (urlCursor.value !== undefined) go({ cursor: null });
  timeline.setWindow(next);
}
watch(timeline.tableWindow, (w) => {
  if (timeline.tableMovedByUser.value) return;
  // The window of the link was placed: the cursor of the link is for it.
  if (w !== null && cursorWindow.value === windowKey(w)) return;
  if (openSeq.value !== null) anchor.value = openSeq.value;
  if (urlCursor.value !== undefined) go({ cursor: null });
});
// The flag that keeps the window still after an open from the lanes lasts for that event only.
watch(openSeq, (seq) => timeline.keepSkipFor(seq));
watch(detailFailed, (failed) => {
  if (failed) timeline.clearSkip();
});
/** The last row is the oldest event that can be read, and the retention cut the chain there. */
const showRetentionNote = computed(() => {
  const p = page.value;
  const last = events.value.at(-1);
  if (
    p === null ||
    last === undefined ||
    p.olderCursor !== null ||
    !tableReach.value.oldest
  )
    return false;
  return p.floor !== null || (p.retentionFrom !== null && last.seq > 1);
});
useTitle(() => `Ledger · ${view.environmentName.value} · ctxflow`);

/** The search for the neighbour of the open event: running, found nothing, or failed. */
const neighbour = ref<{
  dir: "prev" | "next";
  status: "loading" | "missing" | "error";
} | null>(null);
/** Number of the latest choice of the reader: a neighbour searched before it is dropped. */
let neighbourAsked = 0;
function dropNeighbour(): void {
  neighbourAsked++;
  neighbour.value = null;
}
onScopeDispose(dropNeighbour);

/** The last change of the URL: a key pressed in the lanes waits for it, so fast presses step one event each. */
let navigation: Promise<unknown> = Promise.resolve();
/** Writes the query of the page: `seq` and the table page; the rest stays. */
function go(
  change: {
    seq?: number | null;
    cursor?: string | null;
    /** The window of a windowed table, written with its cursor; null for the whole chain. */
    window?: { from: string; to: string } | "all" | null;
  },
  how: "push" | "replace" = "replace",
): void {
  const query = { ...route.query };
  if (change.seq !== undefined) {
    if (change.seq === null) delete query.seq;
    else query.seq = String(change.seq);
  }
  if (change.cursor !== undefined) {
    if (change.cursor === null) delete query.cursor;
    else query.cursor = change.cursor;
    // The window travels with the cursor: no cursor, no window; a cursor of the whole chain has none.
    delete query.window;
    delete query.windowFrom;
    delete query.windowTo;
    const scope = change.cursor === null ? null : change.window;
    if (scope === "all") {
      query.window = "all";
    } else if (scope) {
      query.windowFrom = scope.from;
      query.windowTo = scope.to;
    }
  }
  navigation = router[how]({ query });
}

/** Opens an event; when the table page lacks it the table moves to a page that starts at it. */
function openEvent(seq: number): void {
  dropNeighbour();
  // The rows kept from the previous window do not count: only a page read for the window now followed does.
  if (rowsCurrent.value && events.value.some((e) => e.seq === seq)) {
    go({ seq });
    return;
  }
  anchor.value = seq;
  go({ seq, cursor: null });
}
/** An event opened from the lanes: the window stays where it is. */
function openFromLanes(seq: number): void {
  if (seq !== openSeq.value) timeline.skipRecentre(seq);
  openEvent(seq);
}
/** The arrows of the lanes: the previous or next event, from the head when none is open. */
async function stepFromLanes(direction: "prev" | "next"): Promise<void> {
  await navigation;
  if (openSeq.value === null) openHead();
  else await openNeighbour(direction);
}
/** Opens the table at the oldest event of the window of the lanes (the link of a dense window). */
const tableLookupFailed = ref(false);
async function viewWindowInTable(): Promise<void> {
  const from = timeline.window.value?.from;
  if (from === undefined) return;
  tableLookupFailed.value = false;
  searching.value = true;
  try {
    const found = await queryClient.query(
      listLedgerEventsOptions({
        path: { environmentId: view.environmentId },
        query: { atTime: new Date(Math.floor(from)).toISOString(), limit: 1 },
      }),
    );
    const first = found.events[0];
    if (first !== undefined) openEvent(first.seq);
    else tableLookupFailed.value = true;
  } catch {
    tableLookupFailed.value = true;
  } finally {
    searching.value = false;
  }
}
function openHead(): void {
  if (page.value !== null) openEvent(page.value.head.seq);
}
/** How long a close waits for the table re-reads that follow it before it lets the focus go. */
const FOCUS_WAIT_MS = 2000;
/** The event whose row takes the focus back after a close, until the user moves the focus elsewhere. */
const pendingFocusSeq = ref<number | null>(null);
let pendingFocusTimer: ReturnType<typeof setTimeout> | undefined;
function clearPendingFocus(): void {
  pendingFocusSeq.value = null;
  clearTimeout(pendingFocusTimer);
}
/** Focuses the row of a seq when it is rendered. */
function focusRow(seq: number): void {
  document
    .querySelector<HTMLElement>(`[data-testid="ledger-row"][data-seq="${seq}"]`)
    ?.focus();
}
// A re-read swaps the rows for new nodes: the focus follows the row when the data rows are back,
// unless the user has put the focus on something else since the close.
watch(
  [events, placeholder],
  () => {
    const seq = pendingFocusSeq.value;
    if (seq === null) return;
    const active = document.activeElement;
    if (active === null || active === document.body) focusRow(seq);
  },
  { flush: "post" },
);
// Any focus or click elsewhere ends the wait.
useEventListener(document, "focusin", (event: FocusEvent) => {
  const target = event.target;
  if (
    pendingFocusSeq.value !== null &&
    !(
      target instanceof HTMLElement &&
      target.dataset.testid === "ledger-row" &&
      target.dataset.seq === String(pendingFocusSeq.value)
    )
  )
    clearPendingFocus();
});
useEventListener(document, "pointerdown", clearPendingFocus);
onScopeDispose(clearPendingFocus);
/** Closes the detail and puts the focus back on its row, also after the table re-reads that follow. */
async function closeDetail(): Promise<void> {
  const seq = openSeq.value;
  dropNeighbour();
  go({ seq: null });
  if (seq === null) return;
  clearPendingFocus();
  pendingFocusSeq.value = seq;
  pendingFocusTimer = setTimeout(clearPendingFocus, FOCUS_WAIT_MS);
  await nextTick();
  focusRow(seq);
}
// Esc closes the detail, unless the user is typing (the search clears itself).
useEventListener(document, "keydown", (event: KeyboardEvent) => {
  if (event.key !== "Escape" || event.defaultPrevented) return;
  const target = event.target;
  if (
    target instanceof HTMLElement &&
    (target.closest("input, textarea, select") !== null ||
      target.closest("[role=dialog]") !== null)
  )
    return;
  if (openSeq.value !== null) void closeDetail();
});

// The head opens by itself, once, on a wide screen and a link with no event.
let autoOpened = false;
watch(
  page,
  (p) => {
    if (autoOpened || p === null) return;
    autoOpened = true;
    if (openSeq.value === null && p.head.hash !== null && wide.value)
      go({ seq: p.head.seq });
  },
  { immediate: true },
);

function older(): void {
  const next = page.value?.olderCursor;
  const last = events.value.at(-1);
  if (!next || last === undefined) return;
  edge.value = { cursor: next, seq: last.seq, from: "older" };
  cursorWindow.value = tableKey.value;
  go({ cursor: next, window: tableBounds.value ?? "all" }, "push");
}
function newer(): void {
  const next = page.value?.newerCursor;
  const first = events.value[0];
  if (!next || first === undefined) return;
  edge.value = { cursor: next, seq: first.seq, from: "newer" };
  cursorWindow.value = tableKey.value;
  go({ cursor: next, window: tableBounds.value ?? "all" }, "push");
}

// Neighbours of the open event.
const openIndex = computed(() =>
  events.value.findIndex((e) => e.seq === openSeq.value),
);
const olderKnown = computed(
  () => events.value[openIndex.value + 1]?.seq ?? null,
);
const newerKnown = computed(() =>
  openIndex.value > 0 ? (events.value[openIndex.value - 1]?.seq ?? null) : null,
);
const prevSeq = computed(() => olderKnown.value ?? (openSeq.value ?? 1) - 1);
const nextSeq = computed(() => newerKnown.value ?? (openSeq.value ?? 0) + 1);
/** The nearest event older than `seq` that can be read. */
async function findOlder(seq: number): Promise<number | null> {
  const found = await queryClient.query(
    listLedgerEventsOptions({
      path: { environmentId: view.environmentId },
      query: { at: seq - 1, limit: 1 },
    }),
  );
  const first = found.events[0];
  return first !== undefined && first.seq < seq ? first.seq : null;
}
/** The nearest event newer than `seq` that can be read: the page of `seq` reads upward through its newer cursor. */
async function findNewer(seq: number): Promise<number | null> {
  const here = await queryClient.query(
    listLedgerEventsOptions({
      path: { environmentId: view.environmentId },
      query: { at: seq, limit: 1 },
    }),
  );
  if (here.newerCursor === null) return null;
  const up = await queryClient.query(
    listLedgerEventsOptions({
      path: { environmentId: view.environmentId },
      query: { cursor: here.newerCursor, limit: 1 },
    }),
  );
  const first = up.events[0];
  return first !== undefined && first.seq > seq ? first.seq : null;
}
async function openNeighbour(dir: "prev" | "next"): Promise<void> {
  const seq = openSeq.value;
  if (seq === null) return;
  const known = dir === "prev" ? olderKnown.value : newerKnown.value;
  if (known !== null) {
    openEvent(known);
    return;
  }
  dropNeighbour();
  const turn = neighbourAsked;
  neighbour.value = { dir, status: "loading" };
  try {
    const target = await (dir === "prev" ? findOlder(seq) : findNewer(seq));
    if (turn !== neighbourAsked) return;
    if (target === null) neighbour.value = { dir, status: "missing" };
    else openEvent(target);
  } catch {
    if (turn !== neighbourAsked) return;
    neighbour.value = { dir, status: "error" };
  }
}
watch(openSeq, dropNeighbour);
// "View event" of a toast, while this page is on screen.
watch(viewEventRequest, (request) => {
  if (request?.environmentId === view.environmentId) openEvent(request.seq);
});

// The hash search drives the loading bar of the shell while it asks.
const shellBar = useViewBusy();
const SEARCH_OWNER = -1;
const searching = ref(false);
/** What the shell bar shows beside the table's reads: the search, the event, the neighbour. */
const barBusy = computed(
  () =>
    searching.value ||
    timelineLate.value ||
    neighbour.value?.status === "loading" ||
    (openSeq.value !== null && detailRead.status.value === "pending"),
);
watch(barBusy, (on) => {
  if (on) shellBar.value = SEARCH_OWNER;
  else if (shellBar.value === SEARCH_OWNER) shellBar.value = null;
});
onScopeDispose(() => {
  if (shellBar.value === SEARCH_OWNER) shellBar.value = null;
});
async function findByHash(hash: string): Promise<"found" | "notfound"> {
  searching.value = true;
  try {
    const event = await queryClient.query(
      findLedgerEventOptions({
        path: { environmentId: view.environmentId, hash },
      }),
    );
    openEvent(event.seq);
    return "found";
  } catch (error) {
    if (errorStatus(error) === 404) return "notfound";
    throw error;
  } finally {
    searching.value = false;
  }
}

/** The server refused the cursor of the link (it was made for another window): the page shows no error for it. */
const cursorRefused = computed(
  () => cursor.value !== undefined && errorStatus(listRead.error.value) === 400,
);
// A link with a cursor the read cannot use (a reload of a page of a window) shows the newest page instead.
watch(cursorRefused, (refused) => {
  if (!refused) return;
  anchor.value = null;
  go({ cursor: null });
});

/** Reads the page again; a cursor the server refuses is dropped. */
function retry(): void {
  if (cursor.value !== undefined && errorStatus(listRead.error.value) === 400) {
    anchor.value = null;
    go({ cursor: null });
  } else void listRead.refresh();
}
const link = computed(
  () => `${window.location.origin}${route.path}?seq=${openSeq.value ?? ""}`,
);
</script>

<template>
  <EnvironmentBoundary :env="view">
    <EdgePage workspace class="min-w-0" data-testid="ledger-page">
      <ViewHeader title="Ledger">
        <LedgerHashSearch v-if="page !== null && !empty" :find="findByHash" />
        <LedgerVerifyButton v-if="page !== null && !empty" />
      </ViewHeader>
      <SplitView
        :open="openSeq !== null && !empty"
        storage-key="ctxflow.ledger-split"
        label="Ledger event"
        close-testid="ledger-detail-close"
        back-testid="ledger-detail-back"
        detail-testid="ledger-detail"
        @close="closeDetail"
      >
        <template #detail-header>
          <span class="font-semibold" data-testid="ledger-detail-title"
            >Ledger event <b>{{ openSeq }}</b></span
          >
        </template>
        <template #detail>
          <LedgerDetail
            v-if="openSeq !== null"
            :seq="openSeq"
            :event="detailEvent"
            :broken-seq="verify.brokenSeq"
            :failed="detailFailed"
            :head="page?.head ?? null"
            :floor="page?.floor ?? null"
            :prev-seq="prevSeq"
            :next-seq="nextSeq"
            :neighbour="neighbour"
            :path-of="view.pathOf"
            :link="link"
            @open-prev="openNeighbour('prev')"
            @open-next="openNeighbour('next')"
            @go-head="openHead"
            @retry="detailRead.refresh()"
          />
        </template>
        <template #list>
          <div class="flex min-h-full flex-col">
            <Alert
              v-if="listRead.error.value !== null && !cursorRefused"
              variant="destructive"
              class="m-4 w-auto"
              data-testid="ledger-page-error"
            >
              <AlertTitle>The ledger did not load</AlertTitle>
              <AlertDescription class="space-y-3">
                <p>
                  The server did not answer the read of this environment's
                  ledger.
                </p>
                <Button
                  variant="outline"
                  size="sm"
                  data-testid="ledger-page-retry"
                  @click="retry"
                  >Retry</Button
                >
              </AlertDescription>
            </Alert>
            <template v-if="page === null">
              <div
                v-if="
                  loading.skeleton.value &&
                  (listRead.error.value === null || cursorRefused)
                "
                aria-busy="true"
                data-testid="ledger-loading"
              >
                <div class="border-b border-border px-4 py-2">
                  <Skeleton class="h-4 w-2/3" />
                </div>
                <div class="px-4 pt-3">
                  <LedgerTable
                    :rows="[]"
                    :open="null"
                    :placeholder="FIRST_PLACEHOLDERS"
                  />
                </div>
              </div>
            </template>
            <template v-else>
              <LedgerEnds
                :head="page.head"
                :floor="page.floor"
                :retention-from="page.retentionFrom"
                :retention-days="retentionDays"
                @open-head="openHead"
              />
              <LedgerVerifyStatus v-if="!empty" @view-event="openEvent" />
              <PanelEmpty
                v-if="empty"
                variant="centered"
                class="p-8"
                data-testid="ledger-empty"
              >
                <h3 class="text-base font-semibold">
                  The ledger has no events yet
                </h3>
                <p class="mt-1 text-sm text-muted-foreground">
                  Every span, resource and scope this environment receives is
                  added to the chain with its hash.
                </p>
                <p class="text-sm text-muted-foreground">
                  Send telemetry with an ingest key and the first events appear
                  here.
                </p>
                <Button as-child class="mt-3.5">
                  <RouterLink :to="view.keysHref"
                    >Set up an ingest key</RouterLink
                  >
                </Button>
              </PanelEmpty>
              <template v-else>
                <LedgerTimeline
                  :range="timelineRange"
                  :overview="timeline.overview.value"
                  :window="timelineWindow"
                  :events="timeline.events.value"
                  :recorded="timeline.recorded.value"
                  :window-buckets="timeline.windowBuckets.value"
                  :open-seq="openSeq"
                  :open-time="detailTime"
                  :broken-seq="verify.brokenSeq"
                  :broken-time="brokenTime"
                  :head-seq="page.head.seq"
                  :floor="page.floor"
                  :retention-from="page.retentionFrom"
                  :retention-days="retentionDays"
                  :oldest-seq="timeline.oldestSeq.value"
                  :error="timeline.failed.value"
                  :blank="
                    timeline.empty.value ||
                    (timeline.window.value === null && !timeline.skeleton.value)
                  "
                  :unreadable="timeline.empty.value"
                  :lookup-failed="tableLookupFailed"
                  :loading="timelineLate"
                  :skeleton="timeline.skeleton.value"
                  @update:window="moveWindow"
                  @open="openFromLanes"
                  @step="(direction) => void stepFromLanes(direction)"
                  @retry="timeline.retry()"
                  @view-table="void viewWindowInTable()"
                />
                <div class="flex items-center gap-3 px-4 pt-3 pb-2">
                  <h2 class="text-sm font-semibold">Events</h2>
                  <p class="ml-auto text-xs text-muted-foreground">
                    Newest first. The gutter joins each event to the one before
                    it.
                  </p>
                </div>
                <div
                  v-if="followedWindow !== null"
                  class="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 pb-2 text-xs text-muted-foreground"
                  data-testid="ledger-table-window"
                >
                  <p>
                    Showing the events of the timeline window
                    <span class="tabular-nums">{{
                      rangeLabel(followedWindow)
                    }}</span>
                  </p>
                  <Button
                    variant="outline"
                    size="sm"
                    class="ml-auto"
                    data-testid="ledger-table-window-all"
                    @click="moveWindow(timelineRange)"
                    >Show the whole chain</Button
                  >
                </div>
                <div
                  v-if="listRead.error.value === null"
                  class="px-4"
                  :aria-busy="paging"
                >
                  <p
                    v-if="windowEmpty"
                    class="py-6 text-center text-sm text-muted-foreground"
                    data-testid="ledger-table-window-empty"
                  >
                    No event recorded in this window.
                  </p>
                  <LedgerTable
                    v-else
                    :rows="rows"
                    :open="openSeq"
                    :placeholder="placeholder"
                    :broken-seq="verify.brokenSeq"
                    @open="openEvent"
                  />
                  <p
                    v-if="showRetentionNote && !paging"
                    class="flex items-center gap-2 py-3 text-xs text-muted-foreground"
                    data-testid="ledger-retention-note"
                  >
                    Older events were removed by the retention{{
                      retentionDays === null ? "" : ` of ${retentionDays} days`
                    }}.{{
                      page.floor === null
                        ? ""
                        : ` The chain continues from the floor at seq ${page.floor.seq}.`
                    }}
                  </p>
                </div>
                <PaginationBar
                  docked
                  class="sticky bottom-0 z-20 mt-auto"
                  :shown="events.length"
                  noun="events"
                  :has-newer="page.newerCursor !== null"
                  :has-older="page.olderCursor !== null"
                  :busy="paging"
                  newer-testid="ledger-page-newer"
                  older-testid="ledger-page-older"
                  @newer="newer"
                  @older="older"
                />
              </template>
            </template>
          </div>
        </template>
      </SplitView>
    </EdgePage>
  </EnvironmentBoundary>
</template>
