<script setup lang="ts">
/**
 * Pipeline runs of an environment, declared and of a trace, newest first: search, filters, a status
 * filter and keyset paging, or the same runs grouped by pipeline, worker, status or day with each group
 * opening to its runs. The state is in the URL.
 */
import { useTitle } from "@vueuse/core";
import { computed } from "vue";
import {
  RouterLink,
  useRoute,
  useRouter,
  type LocationQueryRaw,
} from "vue-router";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import LinkTabs from "@/components/views/LinkTabs.vue";
import NotInstrumented from "@/components/views/NotInstrumented.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import Panel from "@/components/views/Panel.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import PipelineFilters from "@/components/views/PipelineFilters.vue";
import PipelineRunGroups from "@/components/views/PipelineRunGroups.vue";
import PipelineRunList from "@/components/views/PipelineRunList.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import {
  GROUP_BY_LABELS,
  groupByOf,
  PIPELINE_FILTER_KEYS,
  type PipelineFilterState,
} from "@/lib/pipeline-list";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useQueryParam } from "@/composables/useQueryParam";
import { useUrlCursor } from "@/composables/useUrlCursor";
import { useViewLoading } from "@/composables/useViewLoading";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { orpc } from "@/lib/orpc";
import { isLocalZone } from "#shared/format-time";
import { PIPELINE_GROUP_BYS } from "#shared/pipelines";

const PAGE_SIZE = 20;
const STATUSES = [
  { id: "all", label: "All" },
  { id: "failed", label: "Failed" },
] as const;

/** The viewer's IANA zone for the `day` groups: UTC until the app is mounted, like the times. */
function viewerZone(): string {
  return isLocalZone()
    ? Intl.DateTimeFormat().resolvedOptions().timeZone
    : "UTC";
}

const env = useEnvironmentView();
useTitle(() => `Pipelines · ${env.environmentName.value} · ctxflow`);
const route = useRoute();
const router = useRouter();
const param = useQueryParam();
const pager = useUrlCursor("cursor");

const status = computed<"failed" | undefined>(() =>
  param("status") === "failed" ? "failed" : undefined,
);
const groupBy = computed(() => groupByOf(param("groupBy")));
const filters = computed<PipelineFilterState>(() => ({
  q: param("q"),
  name: param("name"),
  worker: param("worker"),
  step: param("step"),
  artifactKind: param("artifactKind"),
  artifactRef: param("artifactRef"),
}));
/** An artifact filter needs its kind and its id: half of it is not applied. */
const apiFilters = computed(() => {
  const f = filters.value;
  const artifact = f.artifactKind !== "" && f.artifactRef !== "";
  return {
    q: f.q === "" ? undefined : f.q,
    name: f.name === "" ? undefined : f.name,
    worker: f.worker === "" ? undefined : f.worker,
    step: f.step === "" ? undefined : f.step,
    artifactKind: artifact ? f.artifactKind : undefined,
    artifactRef: artifact ? f.artifactRef : undefined,
  };
});
/** Keys of the groups that are open, in the URL as repeated `open` params. */
const openGroups = computed<string[]>(() => {
  const v = route.query.open;
  return (Array.isArray(v) ? v : [v]).filter(
    (k): k is string => typeof k === "string",
  );
});
const filtered = computed(
  () =>
    status.value !== undefined ||
    Object.values(apiFilters.value).some((v) => v !== undefined),
);

/** The URL query with `patch` applied (`undefined` drops a param); the cursor and the open groups start again unless the patch sets them. */
function queryWith(
  patch: Record<string, string | string[] | undefined>,
): LocationQueryRaw {
  const dropped = new Set<string>([
    ...pager.params,
    "open",
    ...Object.keys(patch),
  ]);
  const rest = Object.fromEntries(
    Object.entries(route.query).filter(([k]) => !dropped.has(k)),
  );
  const next = Object.fromEntries(
    Object.entries(patch).filter(([, v]) => v !== undefined && v !== ""),
  );
  return { ...rest, ...next };
}
const go = (patch: Record<string, string | string[] | undefined>) =>
  router.push({ query: queryWith(patch) });
function setFilters(next: PipelineFilterState): void {
  void go(
    Object.fromEntries(
      PIPELINE_FILTER_KEYS.map((k) => [
        k,
        next[k] === "" ? undefined : next[k],
      ]),
    ),
  );
}
function toggleGroup(key: string): void {
  const open = openGroups.value;
  void router.push({
    query: {
      ...queryWith({}),
      open: open.includes(key) ? open.filter((k) => k !== key) : [...open, key],
    },
  });
}

const statusTabs = computed(() =>
  STATUSES.map((s) => ({
    ...s,
    to: {
      query: queryWith({ status: s.id === "failed" ? "failed" : undefined }),
    },
  })),
);
const groupTabs = computed(() => [
  {
    id: "none",
    label: "None",
    to: { query: queryWith({ groupBy: undefined }) },
  },
  ...PIPELINE_GROUP_BYS.map((g) => ({
    id: g,
    label: GROUP_BY_LABELS[g],
    to: { query: queryWith({ groupBy: g }) },
  })),
]);
/** Filters in use (the status and the grouping are tabs of the bar): the number on the Filters button below `md`. */
const activeFilters = computed(() => {
  const f = filters.value;
  return [
    f.q,
    f.name,
    f.worker,
    f.step,
    f.artifactKind !== "" && f.artifactRef !== "" ? "artifact" : "",
  ].filter((v) => v !== "").length;
});
const clearTo = computed(() => ({
  query: queryWith({
    status: undefined,
    ...Object.fromEntries(PIPELINE_FILTER_KEYS.map((k) => [k, undefined])),
  }),
}));

/** What the list and the groups share: the range and the filters (the page and the groups add their own). */
const sliceQuery = computed(() => ({
  ...env.range.value,
  tz: groupBy.value === "day" ? viewerZone() : undefined,
  status: status.value,
  ...apiFilters.value,
}));
const reads = useViewReads("Pipelines", env);
const {
  data: page,
  error,
  refresh,
} = useWindowRead(reads, {
  query: () =>
    orpc.envActivity.pipelines.list.queryOptions({
      input: {
        environmentId: env.environmentId,
        ...sliceQuery.value,
        groupBy: groupBy.value ?? undefined,
        cursor: groupBy.value === null ? pager.cursor.value : undefined,
        limit: PAGE_SIZE,
      },
    }),
});
// The filter options fill in when they arrive: the list does not wait for them.
const { data: facets } = useWindowRead(reads, {
  query: () =>
    orpc.envActivity.pipelines.facets.queryOptions({
      input: { environmentId: env.environmentId },
    }),
  secondary: true,
});
const loading = useViewLoading(reads);
env.refreshWhenReady(refresh);
const groupPage = computed(() =>
  page.value !== null && page.value !== undefined && "groups" in page.value
    ? page.value
    : null,
);
const runPage = computed(() =>
  page.value !== null && page.value !== undefined && "items" in page.value
    ? page.value
    : null,
);
const rows = computed(() => runPage.value?.items ?? []);
const nextCursor = computed(() => runPage.value?.nextCursor ?? null);
const rowTo = (r: { ref: string }): string =>
  env.pathOf(`pipelines/${encodeURIComponent(r.ref)}`);
const hasResults = computed(() =>
  groupPage.value === null
    ? rows.value.length > 0
    : groupPage.value.groups.length > 0,
);
</script>

<template>
  <EnvironmentBoundary :env="env">
    <div class="flex min-h-0 flex-1 flex-col lg:overflow-hidden" data-page-edge>
      <RangePicker
        :preset="env.rangePreset.value"
        :range="env.range.value"
        v-bind="loading.picker.value"
        @select="env.setRange"
        @apply="env.setCustomRange"
      />
      <ViewHeader
        title="Pipelines"
        info="Runs of your data pipelines: the steps each ran, what failed, and the turns that received what they produced. A step with no pipeline id is in no run."
      />
      <EnvironmentGate
        :state="env.state.value"
        :loading="loading"
        :caps="env.caps.value"
        :keys-href="env.keysHref"
        :keys="env.keys.value"
        @check="env.recheck"
      >
        <ViewError
          v-if="error"
          class="m-3"
          what="the pipeline runs"
          @retry="refresh()"
        />
        <ListSkeleton v-else-if="loading.skeleton.value && !page" class="p-3" />
        <NotInstrumented
          v-else-if="page && !page.instrumented"
          class="m-3"
          testid="pipelines-not-instrumented"
        />
        <BusyRegion
          v-else-if="page"
          class="flex min-h-0 flex-1 flex-col"
          v-bind="loading.region.value"
        >
          <Toolbar :active-count="activeFilters">
            <template #leading>
              <LinkTabs
                variant="underline"
                :tabs="statusTabs"
                :current="status ?? 'all'"
                label="Status"
                testid="pipeline-status-filter"
                item-testid="pipeline-status-"
              />
            </template>
            <template #filters="{ inSheet }">
              <PipelineFilters
                :model-value="filters"
                :facets="facets ?? null"
                :in-sheet="inSheet"
                @update:model-value="setFilters"
              />
            </template>
            <template #trailing>
              <span class="text-xs whitespace-nowrap text-muted-foreground"
                >Group by</span
              >
              <LinkTabs
                variant="underline"
                :tabs="groupTabs"
                :current="groupBy ?? 'none'"
                label="Group by"
                testid="pipeline-group-by"
                item-testid="pipeline-group-by-"
              />
            </template>
          </Toolbar>
          <Panel scroll>
            <template v-if="groupPage !== null && groupBy !== null">
              <PipelineRunGroups
                v-if="hasResults"
                :groups="groupPage.groups"
                :group-by="groupBy"
                :open="openGroups"
                :environment-id="env.environmentId"
                :query="sliceQuery"
                :row-to="rowTo"
                @toggle="toggleGroup"
              />
              <p
                v-if="groupPage.groupsTruncated"
                class="px-3 py-2 text-xs text-muted-foreground"
                data-testid="pipeline-groups-truncated"
              >
                Only the newest groups are shown.
              </p>
            </template>
            <PipelineRunList
              v-else-if="rows.length > 0"
              :rows="rows"
              :row-to="rowTo"
            />
            <p
              v-if="!hasResults && filtered"
              class="m-3 flex flex-wrap items-center gap-x-3 rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
              data-testid="pipelines-no-results"
            >
              No pipeline runs match these filters.
              <RouterLink
                :to="clearTo"
                class="text-primary underline-offset-2 hover:underline"
                data-testid="pipelines-clear-filters"
                >Clear filters</RouterLink
              >
            </p>
            <p
              v-else-if="!hasResults"
              class="m-3 rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
              data-testid="pipelines-empty"
            >
              No pipeline runs in the window.
            </p>
          </Panel>
          <PaginationBar
            v-if="
              groupPage === null && (rows.length > 0 || pager.hasNewer.value)
            "
            class="shrink-0 border-t border-border bg-sidebar px-3 pt-2! pb-2"
            :noun="rows.length === 1 ? 'run' : 'runs'"
            :shown="rows.length"
            :has-newer="pager.hasNewer.value"
            :has-older="nextCursor !== null"
            :busy="loading.busy.value"
            @newer="pager.newer()"
            @older="nextCursor !== null && pager.older(nextCursor)"
          />
        </BusyRegion>
      </EnvironmentGate>
    </div>
  </EnvironmentBoundary>
</template>
