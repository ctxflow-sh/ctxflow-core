<script setup lang="ts">
/** Calls of the app outside the turns of the agent (HTTP, database, MCP), grouped (6-2, D11). */
import type { AppCallsPage } from "#shared/data-views";
import AppCallGroups from "@/components/views/AppCallGroups.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import { Badge } from "@/components/ui/badge";
import { rangeText } from "@/lib/range";

const env = await useEnvironmentView();
useHead({ title: () => `App calls · ${env.environmentName} · ctxflow` });

const {
  data: page,
  error,
  refresh,
} = await useFetch<AppCallsPage>(
  `/api/environments/${encodeURIComponent(env.environmentId)}/data/app-calls`,
  { query: computed(() => ({ ...env.callWindow.value })) },
);
env.refreshWhenReady(refresh);
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <RangePicker :preset="env.rangePreset.value" @select="env.setRange" />
    <ViewHeader
      title="App calls"
      info="HTTP, database and MCP calls your app made outside the turns of the agent, grouped by service, host and route."
    />
    <EnvironmentGate
      :state="env.state.value"
      :caps="env.caps.value"
      :keys-href="env.keysHref"
      :keys="env.keys.value"
      @check="env.recheck"
    >
      <ViewError v-if="error" what="the app calls" @retry="refresh()" />
      <div
        v-else-if="page"
        class="flex flex-col gap-4"
        data-testid="app-calls-view"
      >
        <div class="flex flex-wrap items-center gap-2">
          <Badge
            variant="outline"
            class="text-muted-foreground"
            data-testid="app-calls-window"
            >{{ rangeText(page.window.from, page.window.to) }}</Badge
          >
        </div>
        <AppCallGroups
          v-if="page.items.length > 0"
          :page="page"
          :environment-id="env.environmentId"
        />
        <p
          v-else
          class="rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
          data-testid="app-calls-empty"
        >
          No app calls in the window.
        </p>
        <p
          v-if="page.groupCount > page.items.length"
          class="text-xs text-muted-foreground"
          data-testid="app-calls-cut"
        >
          {{ page.items.length }} of {{ page.groupCount }} groups · most calls
          first
        </p>
      </div>
    </EnvironmentGate>
  </div>
</template>
