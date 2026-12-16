<script setup lang="ts">
/**
 * The detail of one App calls group, the body of its panel: its counts and latencies as figures, a link
 * to the traces of its service and its calls, newest first, a page at a time.
 */

import { RouterLink } from "vue-router";
import type { AppCallGroup } from "#shared/data-views";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import AppCallGroupCalls from "@/components/views/AppCallGroupCalls.vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import { countText } from "@/lib/app-call-group";
import { formatStat } from "@/lib/turn-view";

const pathOf = useEnvPathOf();
defineProps<{
  group: AppCallGroup;
  /** `from` and `to` of the window the groups were counted in. */
  window: { from: string; to: string };
  environmentId: string;
}>();
</script>

<template>
  <div data-testid="app-call-detail">
    <KpiStrip :cols="3">
      <KpiTile title="Calls" :value="group.calls" testid="app-call-kpi" />
      <KpiTile
        title="Reads"
        :value="countText(group.reads)"
        testid="app-call-kpi"
      />
      <KpiTile
        title="Writes"
        :value="countText(group.writes)"
        testid="app-call-kpi"
      />
      <KpiTile
        title="Errors"
        :value="group.errors"
        :tone="group.errors > 0 ? 'failed' : 'neutral'"
        testid="app-call-kpi"
      />
      <KpiTile
        title="Median"
        :value="formatStat(group.medianMs)"
        testid="app-call-kpi"
      />
      <KpiTile
        title="p95"
        :value="formatStat(group.p95Ms)"
        testid="app-call-kpi"
      />
    </KpiStrip>
    <p
      v-if="group.serviceName !== null"
      class="border-b border-border px-3.5 py-2 text-xs"
    >
      <RouterLink
        :to="{ path: pathOf('traces'), query: { service: group.serviceName } }"
        class="text-primary underline-offset-2 hover:underline"
        data-testid="app-call-traces-link"
        >Traces of {{ group.serviceName }}</RouterLink
      >
    </p>
    <PanelHeader title="Calls" />
    <AppCallGroupCalls
      class="px-3.5 py-1"
      :group="group"
      :window="window"
      :environment-id="environmentId"
    />
  </div>
</template>
