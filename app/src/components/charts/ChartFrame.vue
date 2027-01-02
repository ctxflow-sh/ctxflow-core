<script setup lang="ts">
/**
 * What every chart shares around its drawing: a text name, the axis labels, the mark of the points with no
 * measure, a readout of one point under the pointer or the arrow keys, and the values as a table for screen
 * readers. The slot draws the plot with {@link PLOT_MARGIN}.
 */
import { computed, ref } from "vue";
import ChartAxisLabels from "./ChartAxisLabels.vue";
import { PLOT_MARGIN, type DayValue, type FrameProps } from "./types";

const props = defineProps<
  FrameProps & {
    /** The series on screen, for the readout and the table. */
    series: ReadonlyArray<{
      key: string;
      label: string;
      color: string;
      values: DayValue[];
    }>;
    /** Points sit in the middle of equal slots (bars), not on the edges of the plot (lines). */
    slotted?: boolean;
  }
>();

const active = ref<number | null>(null);
const count = computed(() => props.labels.length);

/** Where point `i` is, 0 to 1 across the plot. */
function position(i: number): number {
  if (props.slotted) return (i + 0.5) / count.value;
  return count.value > 1 ? i / (count.value - 1) : 0.5;
}

/** The point nearest to the pointer. */
function point(event: PointerEvent): void {
  if (!(event.currentTarget instanceof HTMLElement)) return;
  const box = event.currentTarget.getBoundingClientRect();
  const at = (event.clientX - box.left) / box.width;
  const i = props.slotted
    ? Math.floor(at * count.value)
    : Math.round(at * (count.value - 1));
  active.value = Math.min(count.value - 1, Math.max(0, i));
}

const STEP: Record<string, number> = {
  ArrowLeft: -1,
  ArrowRight: 1,
  PageDown: -7,
  PageUp: 7,
  Home: -Infinity,
  End: Infinity,
};

function key(event: KeyboardEvent): void {
  if (event.key === "Escape") {
    active.value = null;
    return;
  }
  const step = STEP[event.key];
  if (step === undefined) return;
  event.preventDefault();
  const from = active.value ?? count.value - 1;
  active.value = Math.min(count.value - 1, Math.max(0, from + step));
}

/** The values of point `i`, in words. */
function valueAt(values: DayValue[], i: number): string {
  if (i < (props.gap?.count ?? 0)) return "not measured";
  const value = values[i];
  if (value === undefined) return "no data";
  return value === null ? "not measured" : props.format(value);
}

const readout = computed(() => {
  const i = active.value;
  if (i === null || i >= count.value) return null;
  return {
    i,
    label: props.labels[i] ?? "",
    at: position(i),
    rows: props.series.map((s) => ({ ...s, value: valueAt(s.values, i) })),
  };
});

const spoken = computed(() => {
  const i = readout.value?.i ?? count.value - 1;
  const values = props.series.map((s) => `${s.label} ${valueAt(s.values, i)}`);
  return `${props.labels[i] ?? ""}: ${values.join(", ")}`;
});

/** Where the points with no measure are. */
const gapStyle = computed(() => ({
  left: `${PLOT_MARGIN.left}px`,
  top: `${PLOT_MARGIN.top}px`,
  bottom: `${PLOT_MARGIN.bottom}px`,
  width: `calc((100% - ${PLOT_MARGIN.left + PLOT_MARGIN.right}px) * ${(props.gap?.count ?? 0) / count.value})`,
}));

/** Left edge of a point of the plot as a CSS length. */
function leftOf(at: number): string {
  return `calc(${PLOT_MARGIN.left}px + (100% - ${PLOT_MARGIN.left + PLOT_MARGIN.right}px) * ${at})`;
}
</script>

<template>
  <div class="min-w-0 pl-2.5" role="figure" :aria-label="name">
    <div class="relative" :style="{ height: `${height}px` }">
      <div
        v-if="gap?.text && gap.count > 0"
        class="absolute bg-muted"
        :style="gapStyle"
        aria-hidden="true"
      />
      <div class="chart-plot relative h-full" aria-hidden="true">
        <slot />
      </div>
      <!-- Its text sits over the plot, so no grid line crosses it. -->
      <div
        v-if="gap?.text && gap.count > 0"
        class="@container pointer-events-none absolute flex items-center justify-center overflow-hidden px-1 text-center font-mono text-[11px] text-muted-foreground"
        :style="gapStyle"
        aria-hidden="true"
      >
        <!-- An area too narrow for the words stays unlabelled: the text never covers a value. -->
        <span class="hidden bg-muted px-1 @min-[4.5rem]:inline">{{
          gap.text
        }}</span>
      </div>
      <div
        class="absolute rounded-sm outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
        :style="{
          left: `${PLOT_MARGIN.left}px`,
          right: `${PLOT_MARGIN.right}px`,
          top: `${PLOT_MARGIN.top}px`,
          bottom: `${PLOT_MARGIN.bottom}px`,
        }"
        role="slider"
        tabindex="0"
        :aria-label="`${pointName ?? 'Day'} of ${name}`"
        aria-valuemin="1"
        :aria-valuemax="count"
        :aria-valuenow="(readout?.i ?? count - 1) + 1"
        :aria-valuetext="spoken"
        data-testid="chart-readout-control"
        @pointermove="point"
        @pointerdown="point"
        @pointerleave="active = null"
        @keydown="key"
        @focus="active ??= count - 1"
        @blur="active = null"
      />
      <template v-if="readout">
        <div
          class="pointer-events-none absolute w-px bg-muted-foreground/60"
          :style="{
            left: leftOf(readout.at),
            top: `${PLOT_MARGIN.top}px`,
            bottom: `${PLOT_MARGIN.bottom}px`,
          }"
          aria-hidden="true"
        />
        <div
          class="pointer-events-none absolute top-1 z-10 rounded-md border border-border bg-popover px-2 py-1 text-[11px] whitespace-nowrap text-popover-foreground shadow-md"
          :class="readout.at > 0.5 ? '-translate-x-[calc(100%+8px)]' : 'ml-2'"
          :style="{ left: leftOf(readout.at) }"
          data-testid="chart-readout"
          aria-hidden="true"
        >
          <p class="font-medium">{{ readout.label }}</p>
          <p
            v-for="r in readout.rows"
            :key="r.key"
            class="flex items-center gap-1.5 tabular-nums"
          >
            <span class="h-0.5 w-3" :style="{ background: r.color }" />
            <span class="max-w-40 truncate text-muted-foreground">{{
              r.label
            }}</span>
            <span class="ml-auto pl-2 font-mono">{{ r.value }}</span>
          </p>
        </div>
      </template>
    </div>
    <ChartAxisLabels :labels="labels" />
    <div class="sr-only">
      <table>
        <caption>
          {{
            name
          }}
        </caption>
        <thead>
          <tr>
            <th scope="col">{{ pointName ?? "Day" }}</th>
            <th v-for="s in series" :key="s.key" scope="col">{{ s.label }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(label, i) in labels" :key="i">
            <th scope="row">{{ label }}</th>
            <td v-for="s in series" :key="s.key">{{ valueAt(s.values, i) }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
