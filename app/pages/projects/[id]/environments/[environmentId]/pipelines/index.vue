<script setup lang="ts">
/** Pipeline runs of an environment, declared and of a trace, newest first, with a status filter and keyset paging (7-3). */
import type { LocationQueryRaw } from "vue-router";
import type { PipelineRunPage } from "#shared/pipelines";
import RangePicker from "@/components/app/RangePicker.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import NotInstrumented from "@/components/views/NotInstrumented.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import PipelineRunList from "@/components/views/PipelineRunList.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";

const PAGE_SIZE = 20;
const STATUSES = [
  { id: "all", label: "All" },
  { id: "failed", label: "Failed" },
] as const;

const env = await useEnvironmentView({ defaultRange: "all" });
useHead({ title: () => `Pipelines · ${env.environmentName} · ctxflow` });
const param = useQueryParam();
const pager = useUrlCursor("cursor");
const status = computed(() =>
  param("status") === "failed" ? "failed" : undefined,
);

const {
  data: page,
  error,
  refresh,
} = await useFetch<PipelineRunPage>(
  `/api/environments/${encodeURIComponent(env.environmentId)}/pipelines`,
  {
    query: computed(() => ({
      ...env.range.value,
      status: status.value,
      cursor: pager.cursor.value,
      limit: PAGE_SIZE,
    })),
  },
);
env.refreshWhenReady(refresh);
const rows = computed(() => page.value?.items ?? []);
const nextCursor = computed(() => page.value?.nextCursor ?? null);
const route = useRoute();
/** The status link keeps the range and drops the cursor: a filter change starts at the newest page. */
function statusQuery(id: string): LocationQueryRaw {
  const rest = Object.fromEntries(
    Object.entries(route.query).filter(
      ([k]) => k !== "status" && !pager.params.includes(k as never),
    ),
  );
  return id === "failed" ? { ...rest, status: "failed" } : rest;
}
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <RangePicker :preset="env.rangePreset.value" @select="env.setRange" />
    <ViewHeader
      title="Pipelines"
      info="Runs of your data pipelines: the steps each ran, what failed, and the turns that received what they produced. A run of a trace groups the steps of a trace that declared no pipeline."
    />
    <EnvironmentGate
      :state="env.state.value"
      :caps="env.caps.value"
      :keys-href="env.keysHref"
      :keys="env.keys.value"
      @check="env.recheck"
    >
      <ViewError v-if="error" what="the pipeline runs" @retry="refresh()" />
      <NotInstrumented
        v-else-if="page && !page.instrumented"
        testid="pipelines-not-instrumented"
      />
      <template v-else-if="page">
        <nav
          class="mb-3 flex gap-1.5"
          aria-label="Status"
          data-testid="pipeline-status-filter"
        >
          <NuxtLink
            v-for="s in STATUSES"
            :key="s.id"
            :to="{ query: statusQuery(s.id) }"
            :class="[
              'rounded-md border px-2.5 py-1 font-mono text-xs',
              (status ?? 'all') === s.id
                ? 'border-primary bg-accent text-accent-foreground'
                : 'border-border text-muted-foreground hover:text-foreground',
            ]"
            :aria-current="(status ?? 'all') === s.id ? 'page' : undefined"
            :data-testid="`pipeline-status-${s.id}`"
            >{{ s.label }}</NuxtLink
          >
        </nav>
        <PipelineRunList
          v-if="rows.length > 0"
          :rows="rows"
          :row-to="(r) => env.pathOf(`pipelines/${r.ref}`)"
        />
        <p
          v-else
          class="rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
          data-testid="pipelines-empty"
        >
          {{
            status === "failed"
              ? "No failed pipeline runs in the window."
              : "No pipeline runs in the window."
          }}
        </p>
        <PaginationBar
          v-if="rows.length > 0 || pager.hasNewer.value"
          :noun="rows.length === 1 ? 'run' : 'runs'"
          :shown="rows.length"
          :has-newer="pager.hasNewer.value"
          :has-older="nextCursor !== null"
          @newer="pager.newer()"
          @older="nextCursor !== null && pager.older(nextCursor)"
        />
      </template>
    </EnvironmentGate>
  </div>
</template>
