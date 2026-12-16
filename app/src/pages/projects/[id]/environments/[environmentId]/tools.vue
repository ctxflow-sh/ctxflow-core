<script setup lang="ts">
/** Tool calls per end user of an environment: per-user summary and the calls list. */
import { useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import type { ActionUsersPage, ToolStatsPage } from "#shared/actions";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import ActionsSummary from "@/components/views/ActionsSummary.vue";
import ActionsTable from "@/components/views/ActionsTable.vue";
import ActionUsersList from "@/components/views/ActionUsersList.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import ToolStatsTable from "@/components/views/ToolStatsTable.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import WindowNote from "@/components/views/WindowNote.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import { Badge } from "@/components/ui/badge";
import { Loader2Icon } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { useAfterDelay } from "@/composables/useAfterDelay";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useQueryParam } from "@/composables/useQueryParam";
import { useUrlCursor } from "@/composables/useUrlCursor";
import { useViewLoading } from "@/composables/useViewLoading";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { orpc } from "@/lib/orpc";
import { rangeText } from "@/lib/range";

const env = useEnvironmentView();
useTitle(() => `Tools · ${env.environmentName.value} · ctxflow`);

const queryClient = useQueryClient();
const route = useRoute();
const router = useRouter();

const param = useQueryParam();
/** The user filter needs S2: without it the field is disabled and the URL drops it (known once the environment loaded). */
const userEnabled = computed(() => !env.ready.value || env.has(["S2"]));
const user = computed(() =>
  userEnabled.value && param("user") !== "" ? param("user") : null,
);
const unattributed = computed(
  () => userEnabled.value && param("unattributed") === "1",
);
const userInput = ref(user.value ?? "");
watch(user, (v) => (userInput.value = v ?? ""));

/** The range of the lists: the one of the call window, so the figures of the page agree. */
const listRange = computed(() => ({ ...env.callWindow.value }));

const calls = useUrlCursor("cursor");
const users = useUrlCursor("ucursor");

/** The current query without the params `names`. */
function withoutParams(names: readonly string[]) {
  return Object.fromEntries(
    Object.entries(route.query).filter(([key]) => !names.includes(key)),
  );
}

/** Sets the filters of the calls list in the URL; the calls list starts again from its newest page. */
function setFilter(next: { user?: string; unattributed?: boolean }): void {
  const query: Record<string, string | null | (string | null)[]> =
    withoutParams(["user", "unattributed", ...calls.params]);
  if (next.user) query.user = next.user;
  if (next.unattributed) query.unattributed = "1";
  void router.replace({ query });
}
// Without S2 a `?user=` or `?unattributed=` of the URL is dropped from it too.
watch(
  userEnabled,
  (enabled) => {
    if (!enabled && (param("user") !== "" || param("unattributed") !== "")) {
      setFilter({});
    }
  },
  { immediate: true },
);

const reads = useViewReads("Tools", env, { window: "calls" });
const {
  data: usersPage,
  error: usersError,
  refresh: refreshUsers,
} = useWindowRead(reads, {
  query: () =>
    orpc.envActivity.actions.users.queryOptions({
      input: {
        environmentId: env.environmentId,
        ...listRange.value,
        cursor: users.cursor.value,
      },
    }),
});
const {
  data: callsPage,
  error: callsError,
  refresh: refreshCalls,
} = useWindowRead(reads, {
  query: () =>
    orpc.envActivity.actions.calls.queryOptions({
      input: {
        environmentId: env.environmentId,
        ...listRange.value,
        cursor: calls.cursor.value,
        user: user.value ?? undefined,
        unattributed: unattributed.value ? true : undefined,
      },
    }),
});

const {
  data: toolStats,
  error: toolStatsError,
  refresh: refreshToolStats,
} = useWindowRead(reads, {
  query: () =>
    orpc.envActivity.actions.tools.queryOptions({
      input: { environmentId: env.environmentId, ...env.callWindow.value },
    }),
});
const loading = useViewLoading(reads);
/** The window the per-tool figures cover, as the API applied it. */
const toolStatsWindow = computed(() =>
  toolStats.value === null || toolStats.value === undefined
    ? null
    : rangeText(toolStats.value.window.from, toolStats.value.window.to),
);

/** Tools read after the first page ("more", D1: none is out of reach); a new response starts again. */
const furtherTools = ref<ToolStatsPage["items"]>([]);
const toolsNextOffset = ref<number | null>(null);
const loadingTools = ref(false);
const toolsMoreFailed = ref(false);
const loadingToolsLate = useAfterDelay(loadingTools);
watch(
  toolStats,
  (p) => {
    furtherTools.value = [];
    toolsNextOffset.value = p?.nextOffset ?? null;
    toolsMoreFailed.value = false;
  },
  { immediate: true },
);
/** The first page of tools with the ones read since. */
const shownToolStats = computed<ToolStatsPage | null>(() =>
  toolStats.value === null || toolStats.value === undefined
    ? null
    : {
        ...toolStats.value,
        items: [...toolStats.value.items, ...furtherTools.value],
      },
);
async function loadMoreTools(): Promise<void> {
  const current = toolStats.value;
  const offset = toolsNextOffset.value;
  if (!current || offset === null || loadingTools.value) return;
  loadingTools.value = true;
  toolsMoreFailed.value = false;
  try {
    const next = await queryClient.fetchQuery({
      ...orpc.envActivity.actions.tools.queryOptions({
        input: {
          environmentId: env.environmentId,
          from: current.window.from,
          to: current.window.to,
          offset,
        },
      }),
      staleTime: 0,
    });
    furtherTools.value = [...furtherTools.value, ...next.items];
    toolsNextOffset.value = next.nextOffset;
  } catch {
    toolsMoreFailed.value = true;
  } finally {
    loadingTools.value = false;
  }
}

/** The summary only comes with the first page of users: later pages keep the one seen. */
const summary = ref<ActionUsersPage["summary"] | null>(null);
/** A page opened on a later page of users (a reload, a link) has no summary: read it from the first page. */
async function ensureSummary(): Promise<void> {
  const page = usersPage.value;
  if (summary.value !== null || !page || page.unavailable !== null) return;
  if (page.summary) {
    summary.value = page.summary;
    return;
  }
  const first = await queryClient.fetchQuery(
    orpc.envActivity.actions.users.queryOptions({
      input: {
        environmentId: env.environmentId,
        ...listRange.value,
        limit: 1,
      },
    }),
  );
  summary.value = first.summary;
}
watch(
  usersPage,
  (p) => {
    if (p?.summary) summary.value = p.summary;
    else void ensureSummary();
  },
  { immediate: true },
);

env.refreshWhenReady(refreshUsers, refreshCalls, refreshToolStats);
/** A new range starts both lists from their newest page. */
watch(env.rangeKey, () => {
  if (env.restoring.value) return;
  void router.replace({
    query: withoutParams([...calls.params, ...users.params]),
  });
});
async function retry(): Promise<void> {
  await Promise.all([refreshUsers(), refreshCalls(), refreshToolStats()]);
}

const filtered = computed(() => user.value !== null || unattributed.value);

function selectUser(ref_: string | null): void {
  setFilter({ user: ref_ ?? undefined });
}
function toggleUnattributed(): void {
  setFilter({ unattributed: !unattributed.value });
}
function applyInput(): void {
  const next = userInput.value.trim();
  if (next !== (user.value ?? "")) selectUser(next === "" ? null : next);
}
function clearFilter(): void {
  setFilter({});
}

/** The turn page opens the call (`?call=`): the id of an action is the hashed span ref of its head row (`TurnToolCall.spanRef`). */
const turnTo = (row: { turnRef: string; id: string }) => ({
  path: env.pathOf(`turns/${row.turnRef}`),
  query: { call: String(row.id) },
});
const conversationTo = (row: { conversationRef: string | null }) =>
  row.conversationRef === null
    ? null
    : env.pathOf(`conversations/${row.conversationRef}`);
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
        title="Tools"
        info="Tool calls made on behalf of each end user. Identity is the user id as the agent sent it; it is not verified."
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
          v-if="usersError || callsError || toolStatsError"
          class="m-3"
          what="the actions"
          @retry="retry"
        />
        <ListSkeleton
          v-else-if="loading.skeleton.value && !(usersPage && callsPage)"
          class="p-3"
        />
        <UnavailableBanner
          v-else-if="callsPage?.unavailable"
          class="m-3"
          what="Actions per user"
          :missing="env.missing(['S2', 'S3'])"
          :reason="callsPage.unavailable"
          testid="unavailable-actions"
        />
        <BusyRegion
          v-else-if="usersPage && callsPage"
          class="flex min-h-0 flex-1 flex-col"
          v-bind="loading.region.value"
        >
          <ActionsSummary
            v-if="!usersPage.unavailable && summary"
            :summary="summary"
          />
          <div
            class="grid min-h-0 flex-1 lg:grid-cols-2"
          >
            <div
              class="flex min-w-0 flex-col border-border lg:min-h-0 lg:overflow-auto lg:border-r"
            >
              <UnavailableBanner
                v-if="usersPage.unavailable"
                class="m-3"
                what="Totals and the per-user list"
                :missing="env.missing(['S2', 'S3'])"
                :reason="usersPage.unavailable"
                testid="unavailable-actions-users"
              />
              <template v-else>
                <Panel v-if="toolStats && !toolStats.unavailable">
                  <template #header>
                    <PanelHeader title="Per tool">
                      <Badge
                        v-if="toolStatsWindow !== null"
                        variant="outline"
                        class="text-muted-foreground"
                        data-testid="tool-stats-window"
                        >{{ toolStatsWindow }}</Badge
                      >
                    </PanelHeader>
                  </template>
                  <ToolStatsTable
                    v-if="shownToolStats && shownToolStats.items.length > 0"
                    :page="shownToolStats"
                    :environment-id="env.environmentId"
                  />
                  <div
                    v-if="
                      shownToolStats &&
                      toolStats.toolCount > shownToolStats.items.length
                    "
                    class="flex flex-wrap items-center gap-3 border-t border-border px-3 py-2 text-xs text-muted-foreground"
                    data-testid="tool-stats-cut"
                  >
                    <span class="tabular-nums"
                      >{{ shownToolStats.items.length }} of
                      {{ toolStats.toolCount }} tools · most calls first</span
                    >
                    <Button
                      v-if="toolsNextOffset !== null"
                      variant="outline"
                      size="sm"
                      :disabled="loadingTools"
                      data-testid="tool-stats-more"
                      @click="loadMoreTools"
                    >
                      <Loader2Icon
                        v-if="loadingToolsLate"
                        class="animate-spin motion-reduce:animate-none"
                        aria-hidden="true"
                      />
                      Show more tools
                    </Button>
                    <template v-if="toolsMoreFailed">
                      <span
                        class="text-destructive"
                        data-testid="tool-stats-more-error"
                        >The tools could not be loaded.</span
                      >
                      <Button
                        variant="outline"
                        size="sm"
                        data-testid="tool-stats-more-retry"
                        @click="loadMoreTools"
                      >
                        Try again
                      </Button>
                    </template>
                  </div>
                  <p
                    v-if="toolStats.items.length === 0"
                    class="m-3 rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
                    data-testid="tool-stats-empty"
                  >
                    No tool calls in the window.
                  </p>
                </Panel>
                <Panel :border="['t']">
                  <template #header>
                    <PanelHeader title="End users" />
                  </template>
                  <ActionUsersList
                    :page="usersPage"
                    :selected-user="user"
                    :unattributed-selected="unattributed"
                    @select-user="selectUser"
                    @select-unattributed="toggleUnattributed"
                  />
                  <PaginationBar
                    class="border-t border-border px-3 pt-2! pb-2"
                    :shown="usersPage.items.length"
                    noun="users"
                    order="most calls first"
                    :has-newer="users.hasNewer.value"
                    :has-older="usersPage.nextCursor !== null"
                    :busy="loading.busy.value"
                    @newer="users.newer"
                    @older="
                      usersPage.nextCursor && users.older(usersPage.nextCursor)
                    "
                  />
                </Panel>
              </template>
            </div>
            <div
              class="flex min-w-0 flex-col border-t border-border lg:min-h-0 lg:border-t-0"
            >
              <Panel scroll>
                <template #header>
                  <PanelHeader title="Calls" :count="callsPage.items.length">
                    <form class="w-40 max-sm:w-28" @submit.prevent="applyInput">
                      <Input
                        v-model="userInput"
                        placeholder="Filter by end user"
                        aria-label="Filter by end user"
                        class="h-6 px-2 font-mono text-xs"
                        :disabled="!userEnabled"
                        data-testid="actions-filter-user"
                        @blur="applyInput"
                      />
                    </form>
                    <Button
                      :variant="unattributed ? 'default' : 'outline'"
                      size="sm"
                      class="h-6 px-2 text-xs"
                      :disabled="!userEnabled"
                      data-testid="actions-filter-unattributed"
                      @click="toggleUnattributed"
                    >
                      Unattributed only
                    </Button>
                    <Button
                      v-if="filtered"
                      variant="ghost"
                      size="sm"
                      class="h-6 px-2 text-xs"
                      data-testid="actions-filter-clear"
                      @click="clearFilter"
                    >
                      Clear filter
                    </Button>
                  </PanelHeader>
                </template>
                <ActionsTable
                  v-if="callsPage.items.length > 0"
                  :rows="callsPage.items"
                  :turn-to="turnTo"
                  :conversation-to="conversationTo"
                />
                <p
                  v-else-if="callsPage.nextCursor !== null"
                  class="m-3 rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
                  data-testid="actions-empty-more"
                >
                  No matching calls in this part of the range. Select Older to
                  search earlier calls.
                </p>
                <p
                  v-else
                  class="m-3 rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
                  data-testid="actions-empty"
                >
                  {{
                    filtered
                      ? "No calls match this filter in the range."
                      : "No tool calls in the range."
                  }}
                </p>
              </Panel>
              <PaginationBar
                class="shrink-0 border-t border-border bg-sidebar px-3 pt-2! pb-2"
                :shown="callsPage.items.length"
                noun="tool calls"
                :has-newer="calls.hasNewer.value"
                :has-older="callsPage.nextCursor !== null"
                :busy="loading.busy.value"
                @newer="calls.newer"
                @older="
                  callsPage.nextCursor && calls.older(callsPage.nextCursor)
                "
              />
            </div>
          </div>
        </BusyRegion>
      </EnvironmentGate>
    </div>
  </EnvironmentBoundary>
</template>
