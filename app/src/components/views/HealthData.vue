<script setup lang="ts">
/**
 * The groups of the data side of Health that a tab shows, one to a column. Overview has the folded
 * "Not measured" line under them. On Pipelines & data each group keeps its room in every state, as a table
 * follows, and no other block reads Health, so a failure is announced here.
 */
import { computed } from "vue";
import HealthGroupPlaceholder from "@/components/views/HealthGroupPlaceholder.vue";
import HealthKpiGroup from "@/components/views/HealthKpiGroup.vue";
import Pulse from "@/components/views/Pulse.vue";
import { SIGNAL_CATALOG } from "#shared/capabilities";
import type { AnalyticsHealthBody as Health } from "@/generated/api/types.gen";
import {
  dataGroups,
  PENDING_GROUPS,
  TAB_GROUPS,
  type KpiLinks,
} from "@/lib/health-data";
import { missingSignal } from "@/lib/missing-signal";
import type { BlockRead } from "@/lib/overview";

const props = defineProps<{
  health: BlockRead<Health>;
  links: KpiLinks;
  tab: keyof typeof TAB_GROUPS;
  /** Signals that stopped, from the status of the environment. */
  stoppedSignals: number;
}>();

/** The borders and the width of the columns of a tab, in their order. */
const COLUMN_CLASS: Record<keyof typeof TAB_GROUPS, readonly string[]> = {
  overview: ["md:col-span-2 lg:col-span-3 lg:border-b-0"],
  pipelines: ["md:border-r", "lg:border-r", "md:col-span-2 lg:col-span-1"],
};

const groups = computed(() => {
  const health = props.health.data;
  return health
    ? dataGroups(
        health.data,
        props.links,
        { ...health.dataReceived, stopped: props.stoppedSignals },
        missingSignal(health, "stale"),
      )
    : null;
});

const columns = computed(() =>
  TAB_GROUPS[props.tab].map((id, i) => ({
    id,
    class: COLUMN_CLASS[props.tab][i],
    shown: groups.value?.filter((g) => g.id === id) ?? [],
    pending: groups.value ? [] : PENDING_GROUPS.filter((g) => g.id === id),
    room:
      props.tab === "pipelines"
        ? PENDING_GROUPS.filter((g) => g.id === id)
        : [],
  })),
);
</script>

<template>
  <div class="flex flex-col">
    <div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3">
      <!-- The content sits over the unseen room of the group, in the same cell. -->
      <div
        v-for="(column, i) in columns"
        :key="column.id"
        class="grid grid-cols-[minmax(0,1fr)] border-b border-border"
        :class="column.class"
      >
        <HealthGroupPlaceholder
          v-for="g in column.room"
          :key="`room-${g.id}`"
          :title="g.title"
          :rows="g.rows"
          :lines-title="g.linesTitle"
          :path-of="links.pathOf"
          :room="g.room"
          class="invisible [grid-area:1/1]"
          aria-hidden="true"
        />
        <HealthKpiGroup
          v-for="g in column.shown"
          :key="g.id"
          :group="g"
          class="[grid-area:1/1]"
        />
        <HealthGroupPlaceholder
          v-for="g in column.pending"
          :key="g.id"
          :title="g.title"
          :rows="g.rows"
          :lines-title="g.linesTitle"
          :path-of="links.pathOf"
          :sub-below="g.subBelow"
          :failed="health.failed"
          :announce="tab === 'pipelines' && i === 0"
          class="[grid-area:1/1]"
          @retry="health.retry()"
        />
      </div>
    </div>

    <p
      v-if="tab === 'overview' && !health.data && !health.failed"
      class="border-t border-border px-4 py-2 text-[13px]"
    >
      <Pulse class="w-56" />
    </p>
    <details
      v-else-if="
        tab === 'overview' && health.data && health.data.notMeasured.length > 0
      "
      class="group border-t border-border px-4 py-2 text-[13px]"
      data-testid="not-measured"
    >
      <summary
        class="flex cursor-pointer list-none flex-wrap items-center gap-1.5 text-muted-foreground"
      >
        <span
          class="size-2 rounded-full bg-muted-foreground/60"
          aria-hidden="true"
        />
        Not measured:
        {{ health.data.notMeasured.map((n) => n.label).join(", ") }}
        <span class="text-primary">— how to enable</span>
      </summary>
      <p class="mt-2 pl-3.5 text-muted-foreground">
        Each figure needs data your environment does not send yet.
      </p>
      <ul class="mt-1 flex flex-col gap-1 pl-3.5">
        <li
          v-for="n in health.data.notMeasured"
          :key="n.figure"
          :data-testid="`not-measured-${n.figure}`"
        >
          {{ n.label }}:
          <a
            v-if="n.docsPath"
            :href="n.docsPath"
            target="_blank"
            rel="noopener noreferrer"
            class="text-primary underline-offset-2 hover:underline"
            >{{ SIGNAL_CATALOG[n.signal].name }} guide</a
          >
          <span v-else class="text-muted-foreground">{{
            SIGNAL_CATALOG[n.signal].name
          }}</span>
        </li>
      </ul>
    </details>
  </div>
</template>
