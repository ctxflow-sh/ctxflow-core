<script setup lang="ts">
/**
 * The detail of one App calls group, the body of its wide, short panel: its counts and latencies in
 * one row of compact figures and its calls, newest first, a page at a time. The link to the traces of
 * its service is in the header of the panel (the page).
 */

import AppCallGroupCalls from "@/components/views/AppCallGroupCalls.vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import { countText } from "@/lib/app-call-group";
import type { StateTone } from "@/lib/state-tone";
import { formatStat } from "@/lib/operation-text";
import { computed } from "vue";
import type { AnalyticsAppCallGroup as AppCallGroup } from "@/generated/api/types.gen";

const props = defineProps<{
  group: AppCallGroup;
  /** `from` and `to` of the window the groups were counted in. */
  window: { from: string; to: string };
  environmentId: string;
}>();

const figures = computed<
  { title: string; value: string | number; tone: StateTone }[]
>(() => [
  { title: "Calls", value: props.group.calls, tone: "neutral" },
  { title: "Reads", value: countText(props.group.reads), tone: "neutral" },
  { title: "Writes", value: countText(props.group.writes), tone: "neutral" },
  {
    title: "Errors",
    value: props.group.errors,
    tone: props.group.errors > 0 ? "failed" : "neutral",
  },
  { title: "Median", value: formatStat(props.group.medianMs), tone: "neutral" },
  { title: "p95", value: formatStat(props.group.p95Ms), tone: "neutral" },
]);
</script>

<template>
  <div class="flex min-h-0 flex-col lg:h-full" data-testid="app-call-detail">
    <KpiStrip compact class="shrink-0">
      <KpiTile
        v-for="f in figures"
        :key="f.title"
        size="compact"
        :title="f.title"
        :value="f.value"
        :tone="f.tone"
        testid="app-call-kpi"
      />
    </KpiStrip>
    <AppCallGroupCalls
      :group="group"
      :window="window"
      :environment-id="environmentId"
    />
  </div>
</template>
