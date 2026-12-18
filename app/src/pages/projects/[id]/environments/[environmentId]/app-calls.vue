<script setup lang="ts">
/**
 * Calls of the app outside the turns of the agent (HTTP, database, MCP), grouped. A group opens
 * (`group` in the query) in a panel above the list with its figures and its calls.
 */

import PanelEmpty from "@/components/views/PanelEmpty.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { ref, computed, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { useAfterDelay } from "@/composables/useAfterDelay";
import { useViewLoading } from "@/composables/useViewLoading";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { useTitle } from "@vueuse/core";
import { Loader2Icon } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import AppCallGroupPanel from "@/components/views/AppCallGroupPanel.vue";
import AppCallGroups from "@/components/views/AppCallGroups.vue";
import SplitView from "@/components/views/SplitView.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import WindowNote from "@/components/views/WindowNote.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import { groupDestination, groupKey } from "@/lib/app-call-group";
import { listAppCallGroupsOptions } from "@/generated/api/@tanstack/vue-query.gen";
import { listAppCallGroups } from "@/generated/api/sdk.gen";
import type {
  AnalyticsAppCallGroup as AppCallGroup,
  AnalyticsAppCallsPage as AppCallsPage,
} from "@/generated/api/types.gen";

const env = useEnvironmentView();
const route = useRoute();
const router = useRouter();
const pathOf = useEnvPathOf();
useTitle(() => `App calls · ${env.environmentName.value} · ctxflow`);

const reads = useViewReads("App calls", env, { window: "calls" });
const {
  data: page,
  error,
  refresh,
} = useWindowRead(reads, {
  query: () =>
    listAppCallGroupsOptions({
      path: { environmentId: env.environmentId },
      query: { ...env.callWindow.value },
    }),
});
const loading = useViewLoading(reads);
env.refreshWhenReady(refresh);

/** Groups read after the first page ("more", D1: none is out of reach); a new page of the first starts again. */
const further = ref<AppCallGroup[]>([]);
const nextOffset = ref<number | null>(null);
const loadingMore = ref(false);
const moreFailed = ref(false);
const loadingMoreLate = useAfterDelay(loadingMore);
watch(
  page,
  (p) => {
    further.value = [];
    nextOffset.value = p?.nextOffset ?? null;
    moreFailed.value = false;
  },
  { immediate: true },
);
/** The first page with the groups read since. */
const shown = computed<AppCallsPage | null>(() =>
  page.value === null || page.value === undefined
    ? null
    : { ...page.value, items: [...page.value.items, ...further.value] },
);

/** The group of the panel: `group` in the query, when it is among the groups read. */
const selected = computed(() => {
  const key = route.query.group;
  return typeof key === "string" && key !== ""
    ? (shown.value?.items.find((g) => groupKey(g) === key) ?? null)
    : null;
});
/** Chooses the group of the panel (null closes it); the choice is in the URL. */
function select(group: AppCallGroup | null): void {
  const query = { ...route.query };
  if (group === null) delete query.group;
  else query.group = groupKey(group);
  void router.replace({ query });
}

// A `group` that the loaded groups do not list is no selection: it leaves the URL.
watch(shown, (p) => {
  if (p && typeof route.query.group === "string" && selected.value === null) {
    select(null);
  }
});

async function loadMore(): Promise<void> {
  const current = page.value;
  const offset = nextOffset.value;
  if (!current || offset === null || loadingMore.value) return;
  loadingMore.value = true;
  moreFailed.value = false;
  try {
    const next = (
      await listAppCallGroups({
        path: { environmentId: env.environmentId },
        query: { from: current.window.from, to: current.window.to, offset },
        throwOnError: true,
      })
    ).data;
    further.value = [...further.value, ...next.items];
    nextOffset.value = next.nextOffset;
  } catch {
    moreFailed.value = true;
  } finally {
    loadingMore.value = false;
  }
}
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage workspace>
      <RangePicker
        :preset="env.rangePreset.value"
        :range="env.range.value"
        v-bind="loading.picker.value"
        @select="env.setRange"
        @apply="env.setCustomRange"
      />
      <ViewHeader
        title="App calls"
        info="HTTP, database and MCP calls your app made outside the turns of the agent, grouped by service, host and route."
      />
      <WindowNote :note="env.callWindowNote.value" class="mx-3 mt-3" />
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
          what="the app calls"
          @retry="refresh()"
        />
        <ListSkeleton v-else-if="loading.skeleton.value && !page" class="p-3" />
        <BusyRegion
          v-else-if="page && shown"
          v-bind="loading.region.value"
          class="flex min-h-0 flex-1 flex-col"
          data-testid="app-calls-view"
        >
          <SplitView
            :open="selected !== null"
            orientation="vertical"
            storage-key="ctxflow.app-calls-split"
            label="App calls"
            :initial-share="0.45"
            @close="select(null)"
          >
            <template #list>
              <div class="flex h-full min-h-0 flex-col">
                <Panel scroll>
                  <template #header>
                    <PanelHeader title="Calls by service and destination">
                    </PanelHeader>
                  </template>
                  <AppCallGroups
                    v-if="shown.items.length > 0"
                    :page="shown"
                    :selected="selected === null ? null : groupKey(selected)"
                    @select="select"
                  />
                  <PanelEmpty v-else data-testid="app-calls-empty">
                    No app calls in the window.
                  </PanelEmpty>
                </Panel>
                <div
                  v-if="page.groupCount > shown.items.length"
                  class="flex shrink-0 flex-wrap items-center gap-3 border-t border-border bg-sidebar px-3 py-2 text-xs text-muted-foreground"
                  data-testid="app-calls-cut"
                >
                  <span class="tabular-nums"
                    >{{ shown.items.length }} of {{ page.groupCount }} groups ·
                    most calls first</span
                  >
                  <Button
                    v-if="nextOffset !== null"
                    variant="outline"
                    size="sm"
                    :disabled="loadingMore"
                    data-testid="app-calls-more"
                    @click="loadMore"
                  >
                    <Loader2Icon
                      v-if="loadingMoreLate"
                      class="animate-spin motion-reduce:animate-none"
                      aria-hidden="true"
                    />
                    Show more groups
                  </Button>
                  <template v-if="moreFailed">
                    <span
                      class="text-destructive"
                      data-testid="app-calls-more-error"
                      >The groups could not be loaded.</span
                    >
                    <Button
                      variant="outline"
                      size="sm"
                      data-testid="app-calls-more-retry"
                      @click="loadMore"
                    >
                      Try again
                    </Button>
                  </template>
                </div>
              </div>
            </template>
            <template #detail-header>
              <span
                v-if="selected"
                class="min-w-0 truncate text-sm font-medium"
                data-testid="app-call-panel-title"
                >{{ selected.serviceName ?? "none" }}
                <span class="font-normal text-muted-foreground">{{
                  groupDestination(selected)
                }}</span></span
              >
              <RouterLink
                v-if="selected && selected.serviceName !== null"
                :to="{
                  path: pathOf('traces'),
                  query: { service: selected.serviceName },
                }"
                class="ml-auto inline-flex h-6 max-w-[50%] min-w-0 items-center rounded-sm text-xs text-primary underline-offset-2 outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
                data-testid="app-call-traces-link"
                ><span class="truncate"
                  >Traces of {{ selected.serviceName }}</span
                ></RouterLink
              >
            </template>
            <template #detail>
              <AppCallGroupPanel
                v-if="selected"
                :group="selected"
                :window="page.window"
                :environment-id="env.environmentId"
              />
            </template>
          </SplitView>
        </BusyRegion>
      </EnvironmentGate>
    </EdgePage>
  </EnvironmentBoundary>
</template>
