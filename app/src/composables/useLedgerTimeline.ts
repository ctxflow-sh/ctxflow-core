import { refDebounced } from "@vueuse/core";
import { computed, ref, shallowRef, toRaw, watch } from "vue";
import { useWindowRead, type ViewReads } from "@/composables/useWindowRead";
import { spreadTime } from "@/lib/ledger-lanes";
import {
  DENSE_LIMIT,
  centreWindow,
  clampWindow,
  inMiddle,
  initialWindow,
  queryBounds,
  type TimeWindow,
} from "@/lib/ledger-timeline";
import type {
  LedgerEventSummaryBody,
  LedgerTimelineBucketBody,
} from "@/generated/api/types.gen";
import {
  getLedgerTimelineOptions,
  listLedgerEventsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";

/** Buckets of the overview, and of the window (for its density). */
const OVERVIEW_BUCKETS = 180;
const WINDOW_BUCKETS = 100;
/** The most events the API returns in one read: a window of up to this many events draws its marks. */
const EVENTS_LIMIT = DENSE_LIMIT;
/** The wait after the last move of the window before it is read: a drag asks once, not at every pixel. */
const SETTLE_MS = 200;
/** The overview runs this far past now, so an event that has just arrived is inside it. */
const END_MARGIN_MS = 60_000;

/** What the timeline of the ledger page asks of the page. */
export interface LedgerTimelineSource {
  reads: ViewReads;
  environmentId: string;
  /** The retention start: undefined until the page has read it, null when the chain is kept whole. */
  retentionFrom: () => string | null | undefined;
  /** The event open in the detail with the time it was received; null when none is open or it is still loading. */
  open: () => { seq: number; time: number } | null;
  /** The time the window centres on when no event is open (the first row of the table). */
  fallback: () => number | null;
  /** The window a link asks for (its `windowFrom` and `windowTo`): the first window when there is one. */
  linked: () => TimeWindow | null;
  /** The link asks for the whole chain (`window=all`): the first window is the whole range, in whole-chain mode. */
  linkedWhole: () => boolean;
}

/**
 * The state of the timeline of the ledger: the kept range, the window of the lanes (where it starts
 * and how it follows the open event) and the reads that fill it: the overview of the whole range,
 * and the buckets and events of the window.
 */
export function useLedgerTimeline(source: LedgerTimelineSource) {
  const { reads, environmentId } = source;
  const path = { environmentId };
  const endNow = (): number =>
    Math.ceil((Date.now() + END_MARGIN_MS) / END_MARGIN_MS) * END_MARGIN_MS;
  // The range runs to now (plus a margin); the page asks for it again at each read of the page.
  const end = ref(endNow());

  // The oldest readable event: `at=1` lands on it (hidden traces are skipped). Without a retention the
  // range starts at its time; the floor stub hangs from it.
  const oldest = useWindowRead(reads, {
    query: () => listLedgerEventsOptions({ path, query: { at: 1, limit: 1 } }),
    enabled: () => source.retentionFrom() !== undefined,
    secondary: true,
  });
  const oldestEvent = computed(() => oldest.data.value?.events[0] ?? null);
  /** The chain has no event that can be read (all hidden, or none). */
  const empty = computed(
    () => oldest.data.value != null && oldestEvent.value === null,
  );
  const start = computed<number | null>(() => {
    const retention = source.retentionFrom();
    if (retention === undefined) return null;
    const iso = retention ?? oldestEvent.value?.receivedAt;
    return iso === undefined ? null : Date.parse(iso);
  });
  const range = computed<TimeWindow | null>(() =>
    start.value !== null && start.value < end.value
      ? { from: start.value, to: end.value }
      : null,
  );

  const overviewRead = useWindowRead(reads, {
    query: () => {
      const r = range.value ?? { from: end.value - 1, to: end.value };
      const bounds = queryBounds(r);
      return getLedgerTimelineOptions({
        path,
        query: { ...bounds, buckets: OVERVIEW_BUCKETS },
      });
    },
    enabled: () => range.value !== null,
    secondary: true,
  });

  const win = ref<TimeWindow | null>(null);
  const settled = refDebounced(win, SETTLE_MS);
  /**
   * How each window came to be, kept apart from the window: whether the user moved it (a recentre or the
   * first window did not) and whether it is the whole chain. "Whole chain" is a mode set when the window is
   * made, so a range that grows later never changes it.
   */
  const origin = new WeakMap<TimeWindow, { user: boolean; whole: boolean }>();
  // The refs wrap a window in a proxy: the key is the plain object.
  const originOf = (
    w: TimeWindow,
  ): { user: boolean; whole: boolean } | undefined => origin.get(toRaw(w));
  /** Which ends of the range `r` the window `w` holds (the end of the range is `END_MARGIN_MS` past now, so `w` has every event). */
  const reachOf = (
    w: TimeWindow,
    r: TimeWindow,
  ): { oldest: boolean; newest: boolean } => ({
    oldest: w.from <= r.from,
    newest: w.to >= r.to - END_MARGIN_MS,
  });
  /** True when `w` reaches both ends of `r`. */
  const covers = (w: TimeWindow, r: TimeWindow): boolean => {
    const { oldest, newest } = reachOf(w, r);
    return oldest && newest;
  };
  function place(w: TimeWindow, user: boolean, whole: boolean): void {
    origin.set(w, { user, whole });
    win.value = w;
  }
  /** The window moved by the user (the lanes, the brush, the keys, "Show the whole chain"). */
  function setWindow(next: TimeWindow): void {
    const r = range.value;
    if (r === null) return;
    const w = clampWindow(next, r);
    pinned = false;
    place(w, true, covers(w, r));
  }
  /** The bounds the reads use before the first window is settled (they are disabled then). */
  const idleBounds = queryBounds({ from: 0, to: 1 });
  const bounds = computed(() =>
    settled.value === null ? null : queryBounds(settled.value),
  );
  /**
   * The window the events table follows: the settled window, unless it is the whole chain (then null: the
   * table pages the whole chain).
   */
  const tableWindow = computed<TimeWindow | null>(() => {
    const w = settled.value;
    return w === null || originOf(w)?.whole === true ? null : w;
  });
  /** The settled window was put there by the user, not by a recentre or the first placement. */
  const tableMovedByUser = computed(() => {
    const w = settled.value;
    return w !== null && originOf(w)?.user === true;
  });
  /** The window moved and its reads have not started yet (the debounce is running). */
  const settling = computed(() => win.value !== settled.value);
  const bucketsRead = useWindowRead(reads, {
    query: () =>
      getLedgerTimelineOptions({
        path,
        query: {
          ...(bounds.value ?? idleBounds),
          buckets: WINDOW_BUCKETS,
        },
      }),
    enabled: () => bounds.value !== null,
    secondary: true,
  });
  // The count of the window, once the buckets answer for the window now asked (not a previous one).
  const count = computed<number | null>(() => {
    const data = bucketsRead.data.value;
    const b = bounds.value;
    if (data == null || b === null || Date.parse(data.to) !== Date.parse(b.to))
      return null;
    return data.buckets.reduce((sum, x) => sum + x.events, 0);
  });
  // A window of more than the dense limit draws its density: its events are not read.
  const eventsWanted = computed(
    () =>
      count.value !== null && count.value > 0 && count.value <= EVENTS_LIMIT,
  );
  const eventsRead = useWindowRead(reads, {
    query: () =>
      listLedgerEventsOptions({
        path,
        query: {
          ...(bounds.value ?? idleBounds),
          limit: EVENTS_LIMIT,
        },
      }),
    enabled: () => bounds.value !== null && eventsWanted.value,
    secondary: true,
  });
  // What is on screen stays while the next window is read, and when its read fails.
  const shownEvents = shallowRef<LedgerEventSummaryBody[]>([]);
  watch(
    [eventsRead.data, count],
    ([data, n]) => {
      if (n === 0) shownEvents.value = [];
      else if (data != null) shownEvents.value = data.events;
    },
    { immediate: true },
  );
  const shownBuckets = shallowRef<LedgerTimelineBucketBody[]>([]);
  watch(
    bucketsRead.data,
    (data) => {
      if (data != null) shownBuckets.value = data.buckets;
    },
    { immediate: true },
  );

  // The window starts around the open event; a later event moves it only when it is too near an edge. A
  // change of the range alone (its end grows with the clock) never moves it.
  let skip: number | null = null;
  // The window of a link is the user's: the event the link opens never recentres it (until another event
  // opens or the user moves the window).
  let pinned = false;
  let pinnedSeq: number | null = null;
  /** The first window: the one of the link, else around the open event or the first row. */
  function placeFirst(
    r: TimeWindow,
    placed: number | null,
    fallback: number | null,
  ): void {
    const link = source.linked();
    const whole = source.linkedWhole();
    if (link !== null || whole) {
      const w = clampWindow(whole || link === null ? r : link, r);
      place(w, true, whole || covers(w, r));
      pinned = true;
      return;
    }
    const at = placed ?? fallback;
    if (at === null) return;
    const w = initialWindow(at, r);
    place(w, false, covers(w, r));
  }
  /** Moves the window to the open event when it is too near an edge (or out of the window). */
  function followOpen(
    r: TimeWindow,
    current: TimeWindow,
    seq: number,
    placed: number | null,
  ): void {
    if (pinned) {
      pinnedSeq ??= seq;
      if (seq === pinnedSeq) return;
      pinned = false;
    }
    if (skip === seq) {
      skip = null;
      return;
    }
    if (placed !== null && !inMiddle(current, placed)) {
      const w = centreWindow(current, placed, r);
      place(w, false, originOf(current)?.whole === true);
    }
  }
  watch(
    [range, source.open, source.fallback],
    ([r, open, fallback], previous) => {
      const lastOpen = previous[1];
      if (r === null) return;
      const current = win.value;
      const sameOpen =
        open?.seq === lastOpen?.seq && open?.time === lastOpen?.time;
      if (current !== null && sameOpen) return;
      const placed =
        open === null
          ? null
          : spreadTime(shownEvents.value, open.seq, open.time);
      if (current === null) placeFirst(r, placed, fallback);
      else if (open !== null) followOpen(r, current, open.seq, placed);
    },
    { immediate: true },
  );

  const recorded = computed(() =>
    bucketsRead.data.value == null
      ? null
      : shownBuckets.value.reduce((sum, b) => sum + b.events, 0),
  );
  const waiting = computed(
    () =>
      win.value !== null &&
      (win.value !== settled.value ||
        bucketsRead.status.value === "pending" ||
        eventsRead.status.value === "pending" ||
        (eventsWanted.value && eventsRead.status.value === "idle")),
  );
  const loadingOverview = computed(
    () =>
      range.value !== null &&
      overviewRead.data.value === undefined &&
      overviewRead.error.value === null,
  );
  const failed = computed(
    () =>
      [overviewRead, bucketsRead, eventsRead, oldest].find(
        (r) => r.error.value !== null,
      ) !== undefined,
  );

  return {
    range,
    window: win,
    /** The window the reads follow: the one that stayed still for the debounce. */
    settled,
    settling,
    tableWindow,
    tableMovedByUser,
    setWindow,
    /** The next move of the window came from the lanes: the opened event does not recentre it. */
    skipRecentre: (seq: number) => (skip = seq),
    /** Forgets that flag unless it is for `seq` (the event the URL now shows). */
    keepSkipFor: (seq: number | null) => {
      if (skip !== seq) skip = null;
    },
    clearSkip: () => (skip = null),
    /** Which ends of the kept range the window `w` holds: its oldest event and (up to now) its newest. */
    reach: (w: TimeWindow): { oldest: boolean; newest: boolean } => {
      const r = range.value;
      return r === null ? { oldest: true, newest: true } : reachOf(w, r);
    },
    /** Asks for the end of the range again (a read of the page). */
    refreshEnd: () => (end.value = endNow()),
    oldestSeq: computed(() => oldestEvent.value?.seq ?? null),
    empty,
    overview: computed(() => overviewRead.data.value?.buckets ?? null),
    windowBuckets: shownBuckets,
    events: shownEvents,
    recorded,
    /** A read of the window or the overview is on its way. */
    busy: computed(() => waiting.value || loadingOverview.value),
    /** Nothing of the timeline has been read yet. */
    skeleton: computed(
      () =>
        !failed.value &&
        !empty.value &&
        (range.value === null ||
          win.value === null ||
          loadingOverview.value ||
          bucketsRead.data.value === undefined),
    ),
    failed,
    retry: async (): Promise<void> => {
      await Promise.all(
        [overviewRead, bucketsRead, eventsRead, oldest]
          .filter((r) => r.error.value !== null)
          .map((r) => r.refresh()),
      );
    },
  };
}
