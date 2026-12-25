<script setup lang="ts">
/**
 * The groups of the data side of Health on Pipelines & data, one to a column. Each group keeps its room in every
 * state, as a table follows, and no other block of the tab reads Health, so a failure is announced here.
 */
import { computed } from "vue";
import HealthGroupPlaceholder from "@/components/views/HealthGroupPlaceholder.vue";
import HealthKpiGroup from "@/components/views/HealthKpiGroup.vue";
import type { AnalyticsHealthBody as Health } from "@/generated/api/types.gen";
import {
  DATA_GROUPS,
  dataGroups,
  PENDING_GROUPS,
  type KpiLinks,
} from "@/lib/health-data";
import type { BlockRead } from "@/lib/overview";

const props = defineProps<{
  health: BlockRead<Health>;
  links: KpiLinks;
  /** Signals that stopped, from the status of the environment. */
  stoppedSignals: number;
}>();

/** The borders and the width of the columns, in their order. */
const COLUMN_CLASS = [
  "md:border-r",
  "lg:border-r",
  "md:col-span-2 lg:col-span-1",
] as const;

const groups = computed(() => {
  const health = props.health.data;
  return health
    ? dataGroups(health.data, props.links, {
        ...health.dataReceived,
        stopped: props.stoppedSignals,
      })
    : null;
});

const columns = computed(() =>
  DATA_GROUPS.map((id, i) => ({
    id,
    class: COLUMN_CLASS[i],
    shown: groups.value?.filter((g) => g.id === id) ?? [],
    pending: groups.value ? [] : PENDING_GROUPS.filter((g) => g.id === id),
    room: PENDING_GROUPS.filter((g) => g.id === id),
  })),
);
</script>

<template>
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
        :failed="health.failed"
        :announce="i === 0"
        class="[grid-area:1/1]"
        @retry="health.retry()"
      />
    </div>
  </div>
</template>
