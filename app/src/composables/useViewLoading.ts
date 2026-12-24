import { useQueryClient } from "@tanstack/vue-query";
import { computed, onScopeDispose, ref, watch } from "vue";
import { INDICATOR_AFTER_MS } from "@/composables/useAfterDelay";
import { useViewBusy } from "@/composables/useViewBusy";
import { cancelReads, type ViewReads } from "@/composables/useWindowRead";

/** From this wait the view says what it is doing. */
const STEP_AFTER_MS = 3000;
/** From this wait the view shows how far it got, and offers Cancel. */
const PROGRESS_AFTER_MS = 10_000;
/** From this wait the view says the user can leave. */
const BACKGROUND_AFTER_MS = 30_000;
const TICK_MS = 250;

let nextOwner = 1;

/**
 * The loading state of a view, from its reads (`useViewReads`): nothing for a fast read, then
 * the bar, the skeleton, a step text, a progress card with Cancel and finally the note that
 * the user can leave. Every part starts only after its wait, so a quick answer shows none of them.
 */
export function useViewLoading(reads: ViewReads) {
  const queryClient = useQueryClient();
  const primary = computed(() =>
    reads.reads.filter((r) => !r.secondary && r.active.value),
  );
  /** A read is busy while it runs, or before it first ran (the client has not started it yet). */
  const busy = computed(() =>
    primary.value.some(
      (r) =>
        r.status.value === "pending" ||
        (r.status.value === "idle" && !r.loadedOnce.value),
    ),
  );
  /** First load: some read has not had an answer yet, so there is nothing to keep on screen. */
  const initial = computed(
    () => busy.value && primary.value.some((r) => !r.loadedOnce.value),
  );

  const now = ref(0);
  const since = ref(0);
  let timer: ReturnType<typeof setInterval> | undefined;
  const stop = (): void => {
    if (timer !== undefined) clearInterval(timer);
    timer = undefined;
  };
  watch(
    busy,
    (isBusy) => {
      stop();
      if (!isBusy) {
        since.value = 0;
        return;
      }
      since.value = now.value = Date.now();
      timer = setInterval(() => (now.value = Date.now()), TICK_MS);
    },
    { immediate: true, flush: "sync" },
  );
  onScopeDispose(stop);

  /** Time the view has been busy, ms. */
  const elapsed = computed(() =>
    busy.value && since.value > 0 ? now.value - since.value : 0,
  );
  const waited = (ms: number): boolean => elapsed.value >= ms;

  const total = computed(() => primary.value.length);
  const loaded = computed(
    () => primary.value.filter((r) => r.status.value === "success").length,
  );

  /** The bar and the picker spinner. */
  const indicator = computed(() => waited(INDICATOR_AFTER_MS));
  /** The skeleton, for a view with nothing to show yet. */
  const skeleton = computed(() => busy.value && indicator.value);
  /** Something on screen is about to be replaced. A blockwise view dims only then. */
  const replacing = computed(() =>
    reads.blockwise ? primary.value.some((r) => r.stale.value) : !initial.value,
  );
  const dimmed = computed(
    () => busy.value && replacing.value && indicator.value,
  );
  const stepText = computed(() =>
    waited(STEP_AFTER_MS) ? `Reading ${reads.describeRange()}…` : null,
  );
  /** Cancel needs a place to come back to: a first load has none. */
  const canCancel = computed(
    () =>
      // A blockwise view has one when figures are being replaced, even if a read never answered.
      (reads.blockwise ? replacing.value : !initial.value) &&
      reads.lastGood.value !== null,
  );
  /** What the progress card shows (null until the wait is long enough). */
  const progressCard = computed(() => {
    const step = stepText.value;
    if (!waited(PROGRESS_AFTER_MS) || step === null) return null;
    return {
      step,
      loaded: loaded.value,
      total: total.value,
      seconds: Math.floor(elapsed.value / 1000),
      background: waited(BACKGROUND_AFTER_MS),
      cancellable: canCancel.value,
    };
  });
  /** The props of the range picker for this wait: `<RangePicker v-bind>`. */
  const picker = computed(() => ({
    loading: indicator.value,
    step: stepText.value,
  }));
  /** The props of the data area for this wait: `<BusyRegion v-bind>`. */
  const region = computed(() => ({
    busy: busy.value,
    dimmed: dimmed.value,
  }));

  /**
   * Stops the reads of the page and puts back the last range that had its data (the cache
   * shows it at once, with no new request). The reads hold their keys while the range comes
   * back in several steps, so they move once: from the slow key to the restored one.
   */
  async function cancel(): Promise<void> {
    const point = reads.lastGood.value;
    if (point === null) return;
    reads.hold.value = true;
    try {
      // Their answers count as recent again: the cache shows them at once, with no new request.
      for (const key of point.keys) {
        const answer = queryClient.getQueryData(key);
        if (answer !== undefined) queryClient.setQueryData(key, answer);
      }
      cancelReads(reads);
      const query = Object.fromEntries([
        ...Object.entries(point.range.query).filter(
          ([name]) => !reads.keep.includes(name),
        ),
        ...Object.entries(reads.router.currentRoute.value.query).filter(
          ([name]) => reads.keep.includes(name),
        ),
      ]);
      await reads.env.restoreRange({ ...point.range, query }, () => {
        for (const restore of point.extras) restore();
      });
    } finally {
      reads.hold.value = false;
    }
  }

  // The shell draws the bar from this; a page that goes away clears only what it wrote.
  const shell = useViewBusy();
  const owner = nextOwner++;
  watch(
    indicator,
    (visible) => {
      shell.value = visible ? owner : null;
    },
    { immediate: true },
  );
  onScopeDispose(() => {
    if (shell.value === owner) shell.value = null;
  });

  return { busy, skeleton, progressCard, picker, region, cancel };
}
