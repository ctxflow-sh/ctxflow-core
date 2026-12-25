<script setup lang="ts">
/**
 * The data side of Health in three columns (freshness, ingest and artifacts, pipelines) and the folded
 * "Not measured" line.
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
  type KpiGroup,
  type KpiLinks,
} from "@/lib/health-data";
import { missingSignal } from "@/lib/missing-signal";
import type { BlockRead } from "@/lib/overview";

const props = defineProps<{ health: BlockRead<Health>; links: KpiLinks }>();

/** The columns of the grid, each with its groups in order. */
const COLUMNS: ReadonlyArray<{ groups: KpiGroup["id"][]; class: string }> = [
  { groups: ["freshness"], class: "md:border-r lg:border-b-0" },
  { groups: ["ingest", "artifacts"], class: "lg:border-r lg:border-b-0" },
  { groups: ["pipelines"], class: "md:col-span-2 lg:col-span-1 lg:border-b-0" },
];

const groups = computed(() => {
  const health = props.health.data;
  return health
    ? dataGroups(health.data, props.links, missingSignal(health, "stale"))
    : null;
});

const columns = computed(() =>
  COLUMNS.map((column) => ({
    class: column.class,
    shown: column.groups.flatMap(
      (id) => groups.value?.filter((g) => g.id === id) ?? [],
    ),
    pending: groups.value
      ? []
      : column.groups.flatMap((id) =>
          PENDING_GROUPS.filter((g) => g.id === id),
        ),
  })),
);
</script>

<template>
  <div class="flex flex-col">
    <div class="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3">
      <div
        v-for="(column, i) in columns"
        :key="i"
        class="flex flex-col border-b border-border"
        :class="column.class"
      >
        <HealthKpiGroup
          v-for="g in column.shown"
          :key="g.id"
          :group="g"
          class="not-first:border-t not-first:border-border"
        />
        <HealthGroupPlaceholder
          v-for="g in column.pending"
          :key="g.id"
          :title="g.title"
          :labels="g.labels"
          :lines-title="g.linesTitle"
          :sub-below="g.subBelow"
          :failed="health.failed"
          class="not-first:border-t not-first:border-border"
          @retry="health.retry()"
        />
      </div>
    </div>

    <p
      v-if="!health.data && !health.failed"
      class="border-t border-border px-4 py-2 text-[13px]"
    >
      <Pulse class="w-56" />
    </p>
    <details
      v-else-if="health.data && health.data.notMeasured.length > 0"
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
