<script setup lang="ts">
/**
 * A panel around one chart. Its body keeps one height while the values are on their way, when the read
 * failed, when there is nothing to measure and with the chart, so nothing moves when data lands.
 */
import { computed } from "vue";
import ChartPlaceholder from "@/components/charts/ChartPlaceholder.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import Pulse from "@/components/views/Pulse.vue";
import ViewError from "@/components/views/ViewError.vue";

/** Height of the axis labels under a plot, px. */
const AXIS_HEIGHT = 18;

const props = withDefaults(
  defineProps<{
    title: string;
    state: "pending" | "failed" | "unavailable" | "ready";
    /** Height of the plot, px. */
    height: number;
    /** Labels of the points, for the placeholder. */
    labels: string[];
    /** Height of the lines above the plot, px. */
    subHeight?: number;
    /** What could not be loaded. */
    what?: string;
    /** Why there is nothing to measure. */
    reason?: string | null;
    /** The guide to what would measure it. */
    docsPath?: string | null;
    /** What to know about the values, under the chart: two lines, taken from the height of the plot. */
    note?: string | null;
    noteTestid?: string;
    /** For a note that may not fit in its two lines: what an (i) beside it opens in full. */
    noteLabel?: string | null;
    /** A failure here is announced by another block of the same read. */
    quiet?: boolean;
  }>(),
  {
    subHeight: 0,
    what: "the chart",
    reason: null,
    docsPath: null,
    note: null,
    noteTestid: "started-outside",
    noteLabel: null,
  },
);
defineEmits<{ retry: [] }>();

/** Above this length a reason may not fit in its four lines: an (i) then opens it in full. */
const LONG_REASON = 120;

/** Two lines of the note, px. */
const NOTE_HEIGHT = 32;

/** The plot gives its place to the note, so the panel keeps one height. */
const plotHeight = computed(
  () => props.height - (props.note ? NOTE_HEIGHT : 0),
);
const bodyHeight = computed(() => props.subHeight + props.height + AXIS_HEIGHT);
</script>

<template>
  <Panel>
    <template #header>
      <PanelHeader :title="title"><slot name="actions" /></PanelHeader>
    </template>
    <slot name="controls" />
    <div class="flex flex-col pr-2.5" :style="{ minHeight: `${bodyHeight}px` }">
      <template v-if="state === 'pending'">
        <p
          v-if="subHeight > 0"
          class="px-3.5 pt-2 text-lg"
          :style="{ height: `${subHeight}px` }"
        >
          <Pulse class="w-28" />
        </p>
        <ChartPlaceholder :height="height" :labels="labels" />
      </template>
      <ViewError
        v-else-if="state === 'failed'"
        compact
        :quiet="quiet"
        class="flex-1"
        :what="what"
        @retry="$emit('retry')"
      />
      <div
        v-else-if="state === 'unavailable'"
        class="flex flex-1 flex-col items-center justify-center px-4 py-4 text-center text-sm text-muted-foreground"
        data-testid="chart-unavailable"
      >
        <p class="flex items-center gap-1.5">
          Not measured here.
          <InfoPopover
            v-if="reason && reason.length > LONG_REASON"
            :label="`why the ${title} is not measured`"
            :text="`${reason}.`"
            testid="chart-reason-info"
          />
        </p>
        <p v-if="reason" class="line-clamp-4 text-xs" :title="reason">
          {{ reason }}.
        </p>
        <a
          v-if="docsPath"
          :href="docsPath"
          target="_blank"
          rel="noopener noreferrer"
          class="text-xs text-primary underline underline-offset-2"
          data-testid="doc-link"
          >guide</a
        >
        <p v-if="note" class="text-xs" :data-testid="noteTestid">{{ note }}.</p>
      </div>
      <template v-else>
        <div
          v-if="subHeight > 0"
          class="overflow-hidden px-3.5 pt-2"
          :style="{ height: `${subHeight}px` }"
        >
          <slot name="sub" />
        </div>
        <slot :height="plotHeight" />
        <div
          v-if="note"
          class="flex items-start gap-1.5 px-3.5 text-xs text-muted-foreground"
          :style="{ height: `${NOTE_HEIGHT}px` }"
        >
          <p class="line-clamp-2 min-w-0" :data-testid="noteTestid">
            {{ note }}.
          </p>
          <InfoPopover
            v-if="noteLabel"
            :label="noteLabel"
            :text="`${note}.`"
            :testid="`${noteTestid}-info`"
            class="ml-auto"
          />
        </div>
      </template>
    </div>
    <slot name="footer" />
  </Panel>
</template>
