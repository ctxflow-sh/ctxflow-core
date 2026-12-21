<script setup lang="ts">
/**
 * The timeline card of the ledger page: the overview of the whole kept chain with the brush, the
 * bar (zoom, range and scale of the window), the lanes with the chain thread and a help footer.
 * It holds no data of its own: the page reads and passes the window, and this asks it to move.
 */
import { formatDate } from "#shared/format-time";
import { computed, ref } from "vue";
import LedgerKindGlyph from "@/components/ledger/LedgerKindGlyph.vue";
import LedgerLanes from "@/components/ledger/LedgerLanes.vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import LedgerOverview from "@/components/ledger/LedgerOverview.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  MIN_SPAN_MS,
  centreWindow,
  rangeLabel,
  scaleLabel,
  zoomWindow,
  type TimeWindow,
} from "@/lib/ledger-timeline";
import { BLOCK_GAP_PX, spreadTime, type LaneView } from "@/lib/ledger-lanes";
import type { LedgerTimelineBucketBody } from "@/generated/api/types.gen";

const props = defineProps<
  LaneView & {
    /** The overview buckets; null while they are read. */
    overview: LedgerTimelineBucketBody[] | null;
    windowBuckets: LedgerTimelineBucketBody[];
    /** When the event the last verification failed at was received; null when none or still unknown. */
    brokenTime: number | null;
    retentionFrom: string | null;
    retentionDays: number | null;
    /** A read of the timeline failed; the card says so and offers Retry. */
    error: boolean;
    /** The card has nothing to draw (its first reads failed, or no event can be read). */
    blank: boolean;
    /** No event of the chain can be read now. */
    unreadable: boolean;
    /** The link "View in the table" found no event or failed. */
    lookupFailed: boolean;
  }
>();
const emit = defineEmits<{
  "update:window": [TimeWindow];
  open: [seq: number];
  step: [direction: "prev" | "next"];
  retry: [];
  viewTable: [];
}>();

/** The longest window "Zoom to event" opens, ms. */
const EVENT_ZOOM_MAX_MS = 60_000;
/** Rounding of a window end at epoch scale: well above 2^-12 ms and well below the minimum span. */
const SPAN_TOLERANCE_MS = 0.002;
const width = ref(0);
const span = computed(() => props.window.to - props.window.from);
// Epoch milliseconds are doubles with a step of 2^-12 ms, so the span of a minimum window is only near 0.05.
const atMin = computed(() => span.value <= MIN_SPAN_MS + SPAN_TOLERANCE_MS);
const atMax = computed(
  () => span.value >= (props.range.to - props.range.from) * 0.9999,
);
const centre = computed(() => (props.window.from + props.window.to) / 2);

function zoom(factor: number): void {
  emit(
    "update:window",
    zoomWindow(props.window, factor, centre.value, props.range),
  );
}
function whole(): void {
  emit("update:window", { ...props.range });
}
/** A window where the events of the millisecond of the open event show as blocks, the event in the middle. */
function zoomToEvent(): void {
  const ms = props.openTime;
  if (ms === null || props.openSeq === null) return;
  const at = spreadTime(props.events, props.openSeq, ms);
  const sameMs = props.events.filter(
    (e) => Date.parse(e.receivedAt) === ms,
  ).length;
  const room = Math.max(sameMs, 3) * BLOCK_GAP_PX;
  const next = Math.min(
    EVENT_ZOOM_MAX_MS,
    Math.max(MIN_SPAN_MS, (width.value || 900) / room),
  );
  emit(
    "update:window",
    centreWindow({ from: at, to: at + next }, at, props.range),
  );
}
</script>

<template>
  <div class="mx-4 mt-3">
    <section
      class="overflow-hidden rounded-xl border border-border bg-card"
      aria-label="Ledger timeline"
      :aria-busy="skeleton"
      data-testid="ledger-timeline"
    >
      <template v-if="!blank">
        <LedgerOverview
          :range="range"
          :buckets="overview"
          :window="window"
          :skeleton="skeleton"
          :broken-time="brokenTime"
          @update:window="emit('update:window', $event)"
        />
        <div
          class="flex flex-wrap items-center gap-x-3.5 gap-y-2 border-y border-border bg-muted/55 px-3 py-2 text-xs"
          data-testid="ledger-bar"
        >
          <div
            v-if="skeleton"
            class="h-7 w-48 animate-pulse rounded-lg bg-muted motion-reduce:animate-none"
            aria-hidden="true"
          />
          <template v-else>
            <div class="inline-flex gap-1.5" role="group" aria-label="Zoom">
              <Button
                variant="outline"
                size="xs"
                aria-label="Zoom in"
                :disabled="atMin"
                data-testid="ledger-zoom-in"
                @click="zoom(0.5)"
                >+</Button
              >
              <Button
                variant="outline"
                size="xs"
                aria-label="Zoom out"
                :disabled="atMax"
                data-testid="ledger-zoom-out"
                @click="zoom(2)"
                >−</Button
              >
              <Button
                variant="outline"
                size="xs"
                data-testid="ledger-zoom-all"
                @click="whole"
                >Whole chain</Button
              >
              <Button
                v-if="openSeq !== null && openTime !== null"
                variant="outline"
                size="xs"
                data-testid="ledger-zoom-event"
                @click="zoomToEvent"
                >Zoom to event</Button
              >
            </div>
            <span
              class="text-foreground tabular-nums"
              data-testid="ledger-range"
              >{{ rangeLabel(window) }}</span
            >
            <span class="text-muted-foreground" data-testid="ledger-scale">{{
              scaleLabel(window, width || 900)
            }}</span>
            <span
              class="ml-auto hidden items-center gap-3 text-muted-foreground lg:inline-flex"
              aria-hidden="true"
            >
              <span class="inline-flex items-center gap-1.5"
                ><LedgerKindGlyph kind="span" /> Event</span
              >
              <span class="inline-flex items-center gap-1.5"
                ><LedgerKindGlyph kind="span" erased /> Erased</span
              >
              <span class="inline-flex items-center gap-1.5"
                ><span
                  class="inline-block w-[18px] border-t-[1.5px] border-primary"
                />
                Chain link</span
              >
            </span>
          </template>
        </div>
      </template>
      <PanelEmpty
        v-if="unreadable"
        variant="centered"
        class="p-6"
        data-testid="ledger-timeline-empty"
      >
        <p class="text-sm text-muted-foreground">
          No event of this chain can be read now.
        </p>
      </PanelEmpty>
      <Alert
        v-if="lookupFailed"
        variant="destructive"
        class="m-3 w-auto"
        data-testid="ledger-lanes-dense-table-error"
      >
        <AlertTitle>The table did not open</AlertTitle>
        <AlertDescription class="space-y-3">
          <p>No event of this range could be read.</p>
          <Button
            variant="outline"
            size="sm"
            data-testid="ledger-lanes-dense-table-retry"
            @click="emit('viewTable')"
            >Retry</Button
          >
        </AlertDescription>
      </Alert>
      <Alert
        v-if="error"
        variant="destructive"
        class="m-3 w-auto"
        data-testid="ledger-timeline-error"
      >
        <AlertTitle>The timeline did not load</AlertTitle>
        <AlertDescription class="space-y-3">
          <p>The server did not answer a read of the timeline.</p>
          <Button
            variant="outline"
            size="sm"
            data-testid="ledger-timeline-retry"
            @click="emit('retry')"
            >Retry</Button
          >
        </AlertDescription>
      </Alert>
      <template v-if="!blank">
        <LedgerLanes
          :window="window"
          :range="range"
          :events="events"
          :recorded="recorded"
          :buckets="windowBuckets"
          :open-seq="openSeq"
          :open-time="openTime"
          :broken-seq="brokenSeq"
          :head-seq="headSeq"
          :floor="floor"
          :oldest-seq="oldestSeq"
          :loading="loading"
          :skeleton="skeleton"
          @update:window="emit('update:window', $event)"
          @open="emit('open', $event)"
          @step="emit('step', $event)"
          @view-table="emit('viewTable')"
          @resize="width = $event"
        />
        <p
          class="hidden flex-wrap gap-x-4 border-t border-border px-3 py-2 text-xs text-muted-foreground md:flex"
        >
          The line joins each event to the next by seq. Drag the lanes or the
          window to move in time, wheel or + − to zoom, ← → to open the previous
          or next event.
        </p>
      </template>
    </section>
    <p
      v-if="retentionFrom !== null"
      class="pt-1.5 text-xs text-muted-foreground"
      data-testid="ledger-overview-note"
    >
      The overview starts at {{ formatDate(retentionFrom) }}: older events were
      removed by the retention{{
        retentionDays === null ? "" : ` of ${retentionDays} days`
      }}.
    </p>
  </div>
</template>
