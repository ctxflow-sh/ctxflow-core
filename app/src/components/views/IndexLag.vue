<script setup lang="ts">
/**
 * The lag of the index: from the source change and, apart, from the first read for the changes that
 * do not say when the source changed (the two are never mixed), then what is waiting and the changes
 * older than the index, which only the lag from source change leaves out.
 */
import { computed } from "vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import StatusChip from "@/components/views/StatusChip.vue";
import { formatSeconds } from "@/lib/format";
import type { AnalyticsIndexLagBody as Lag } from "@/generated/api/types.gen";

const props = defineProps<{ lag: Lag }>();

/** A lag in words; "not measured" while no change was measured (never a 0). */
const lagText = (seconds: number | null): string =>
  seconds === null ? "not measured" : formatSeconds(seconds);

/**
 * The changes older than their index, or why their number is not known. Only a change that says when
 * its source changed can be told apart, so a 0 is a figure only when the lag from source change has one.
 */
const initialLoad = computed(() => {
  const { initialLoad: count, fromChange } = props.lag;
  if (count > 0 || fromChange.value) return { count, unknown: null };
  // Only the lag that needs the source change time says what would unlock it.
  return {
    count: null,
    unknown: fromChange.unlockedBy
      ? "Not known: no change written in this range says when its source changed."
      : "Not known",
  };
});

const sections = computed(() => [
  {
    testid: "lag-from-change",
    prefix: "lag",
    title: "From source change",
    what: "From source change to its first write in the index",
    none: "No lag could be measured from a source change in this range.",
    note: null,
    figure: props.lag.fromChange,
  },
  {
    testid: "lag-from-read",
    prefix: "lag-read",
    title: "From first read",
    what: "From first read to its first write in the index",
    none: "No lag could be measured from a first read in this range.",
    note: "This is pipeline time. It does not show how long the source was out of date. Send ctxflow.source_modified_at to measure that.",
    figure: props.lag.fromRead,
  },
]);
</script>

<template>
  <div class="flex flex-col gap-3" data-testid="lag-table">
    <section
      v-for="s in sections"
      :key="s.testid"
      class="border-b border-border pb-3"
      :aria-label="s.title"
      :data-testid="s.testid"
      :data-status="s.figure.status"
    >
      <h3 class="flex items-center gap-1.5 text-sm font-medium">
        {{ s.title }}
        <StatusChip v-if="s.figure.status === 'partial'" kind="partial" />
        <InfoPopover
          v-if="s.figure.unlockedBy || s.figure.docsPath"
          :label="s.title"
          :unlocked-by="s.figure.unlockedBy"
          :docs-path="s.figure.docsPath"
          :testid="`${s.testid}-info`"
        />
      </h3>
      <p class="text-xs text-muted-foreground">{{ s.what }}</p>
      <p
        v-if="!s.figure.value || s.figure.value.medianSeconds === null"
        class="mt-1 text-xs text-muted-foreground"
        :data-testid="`${s.prefix}-none`"
      >
        {{ s.figure.reason ?? s.none }}
      </p>
      <dl v-if="s.figure.value" class="mt-2 grid grid-cols-3 gap-x-4">
        <div class="flex flex-col-reverse justify-end">
          <dt class="text-xs text-muted-foreground">median</dt>
          <dd
            class="text-2xl font-semibold tabular-nums"
            :data-testid="`${s.prefix}-median`"
          >
            {{ lagText(s.figure.value.medianSeconds) }}
          </dd>
        </div>
        <div class="flex flex-col-reverse justify-end">
          <dt class="text-xs text-muted-foreground">p95</dt>
          <dd
            class="text-2xl font-semibold tabular-nums"
            :data-testid="`${s.prefix}-p95`"
          >
            {{ lagText(s.figure.value.p95Seconds) }}
          </dd>
        </div>
        <div class="flex flex-col-reverse justify-end">
          <dt class="text-xs text-muted-foreground">changes measured</dt>
          <dd
            class="text-2xl font-semibold text-muted-foreground tabular-nums"
            :data-testid="`${s.prefix}-measured`"
          >
            {{ s.figure.value.measured }}
          </dd>
        </div>
      </dl>
      <p
        v-if="s.note && s.figure.value && s.figure.value.medianSeconds !== null"
        class="mt-2 text-xs text-muted-foreground"
        data-testid="lag-pipeline-note"
      >
        {{ s.note }}
      </p>
    </section>
    <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-sm">
      <dt class="text-muted-foreground">Not indexed yet</dt>
      <dd class="tabular-nums">
        <span
          :class="lag.pending.count > 0 ? 'text-warning' : ''"
          data-testid="lag-pending"
          >{{ lag.pending.count }}</span><template
          v-if="lag.pending.oldestAgeS !== null"
          >, oldest
          <span data-testid="lag-oldest-pending">{{
            formatSeconds(lag.pending.oldestAgeS)
          }}</span></template
        >
      </dd>
      <dt class="text-muted-foreground">Initial load</dt>
      <dd class="tabular-nums" data-testid="lag-initial-load">
        <template v-if="initialLoad.count !== null">
          Of the changes that say when their source changed,
          <span data-testid="lag-initial-load-count">{{
            initialLoad.count
          }}</span>
          {{ initialLoad.count === 1 ? "is" : "are" }} older than the
          index.<template v-if="initialLoad.count > 0">
            {{ initialLoad.count === 1 ? "It is" : "They are" }} not in the lag
            from source change.</template
          >
        </template>
        <template v-else>{{ initialLoad.unknown }}</template>
      </dd>
    </dl>
  </div>
</template>
