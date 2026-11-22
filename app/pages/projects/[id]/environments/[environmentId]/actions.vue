<script setup lang="ts">
/** Tool calls per end user of an environment: per-user summary and the calls list. */
import type { ActionCallPage, ActionUsersPage } from "#shared/actions";
import ActionsSummary from "@/components/views/ActionsSummary.vue";
import ActionsTable from "@/components/views/ActionsTable.vue";
import ActionUsersList from "@/components/views/ActionUsersList.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

const env = await useEnvironmentView();
useHead({ title: () => `Actions · ${env.environmentName} · ctxflow` });

const eid = encodeURIComponent(env.environmentId);
const route = useRoute();
const router = useRouter();

/** Filters of the calls list live in the URL: one user (`user`), or the calls with no user (`unattributed`). */
function param(name: string): string {
  const v = route.query[name];
  const first = Array.isArray(v) ? v[0] : v;
  return typeof first === "string" ? first : "";
}
/** The user filter needs S2: without it the field is disabled and the URL drops it. */
const userEnabled = computed(() => env.has(["S2"]));
const user = computed(() =>
  userEnabled.value && param("user") !== "" ? param("user") : null,
);
const unattributed = computed(
  () => userEnabled.value && param("unattributed") === "1",
);
const userInput = ref(user.value ?? "");
watch(user, (v) => (userInput.value = v ?? ""));

const calls = useUrlCursor("cursor");
const users = useUrlCursor("ucursor");

/** Sets the filters of the calls list in the URL; the calls list starts again from its newest page. */
function setFilter(next: { user?: string; unattributed?: boolean }): void {
  const query = { ...route.query };
  delete query.user;
  delete query.unattributed;
  delete query.cursor;
  if (next.user) query.user = next.user;
  if (next.unattributed) query.unattributed = "1";
  calls.reset();
  void router.replace({ query });
}
// Without S2 a `?user=` or `?unattributed=` of the URL is dropped from it too.
if (
  !userEnabled.value &&
  (param("user") !== "" || param("unattributed") !== "")
) {
  setFilter({});
}

const {
  data: usersPage,
  status: usersStatus,
  error: usersError,
  refresh: refreshUsers,
} = await useFetch<ActionUsersPage>(`/api/environments/${eid}/actions/users`, {
  query: computed(() => ({ ...env.range.value, cursor: users.cursor.value })),
});
const {
  data: callsPage,
  status: callsStatus,
  error: callsError,
  refresh: refreshCalls,
} = await useFetch<ActionCallPage>(`/api/environments/${eid}/actions/calls`, {
  query: computed(() => ({
    ...env.range.value,
    cursor: calls.cursor.value,
    user: user.value ?? undefined,
    unattributed: unattributed.value ? true : undefined,
  })),
});

/** The summary only comes with the first page of users: later pages keep the one seen. */
const summary = ref(usersPage.value?.summary ?? null);
watch(usersPage, (p) => {
  if (p?.summary) summary.value = p.summary;
});

env.refreshWhenReady(refreshUsers, refreshCalls);
/** A new range starts both lists from their newest page. */
watch(env.range, () => {
  users.reset();
  calls.reset();
  const query = { ...route.query };
  delete query.cursor;
  delete query.ucursor;
  void router.replace({ query });
});
async function retry(): Promise<void> {
  await Promise.all([refreshUsers(), refreshCalls()]);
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

const turnTo = (row: { turnId: number }) => env.pathOf(`turns/${row.turnId}`);
const conversationTo = (row: { conversationId: number | null }) =>
  row.conversationId === null
    ? null
    : env.pathOf(`conversations/${row.conversationId}`);
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader
      :eyebrow="`Observe · ${env.environmentName}`"
      title="Actions per user"
      description="Tool calls made on behalf of each end user. Identity is the user id as the agent sent it; it is not verified."
    />
    <EnvironmentGate
      :state="env.state.value"
      :caps="env.caps.value"
      :keys-href="env.keysHref"
      @check="env.recheck"
    >
      <ViewError
        v-if="usersError || callsError"
        what="the actions"
        @retry="retry"
      />
      <UnavailableBanner
        v-else-if="callsPage?.unavailable"
        what="Actions per user"
        :missing="env.missing(['S2', 'S3'])"
        :reason="callsPage.unavailable"
        testid="unavailable-actions"
      />
      <template v-else-if="usersPage && callsPage">
        <UnavailableBanner
          v-if="usersPage.unavailable"
          class="mb-6"
          what="Totals and the per-user list"
          :missing="env.missing(['S2', 'S3'])"
          :reason="usersPage.unavailable"
          testid="unavailable-actions-users"
        />
        <template v-else>
          <ActionsSummary v-if="summary" :summary="summary" class="mb-6" />

          <h2 class="mb-2 text-sm font-medium">End users</h2>
          <ActionUsersList
            :page="usersPage"
            :selected-user="user"
            :unattributed-selected="unattributed"
            @select-user="selectUser"
            @select-unattributed="toggleUnattributed"
          />
          <PaginationBar
            :shown="usersPage.items.length"
            noun="users"
            order="most calls first"
            :has-newer="users.hasNewer.value"
            :has-older="usersPage.nextCursor !== null"
            @newer="users.newer"
            @older="usersPage.nextCursor && users.older(usersPage.nextCursor)"
          />
        </template>

        <div class="mt-8 mb-2 flex flex-wrap items-center gap-3">
          <h2 class="text-sm font-medium">Calls</h2>
          <form class="w-56" @submit.prevent="applyInput">
            <Input
              v-model="userInput"
              placeholder="Filter by end user"
              class="h-9 font-mono text-[13px]"
              :disabled="!userEnabled"
              data-testid="actions-filter-user"
              @blur="applyInput"
            />
          </form>
          <Button
            :variant="unattributed ? 'default' : 'outline'"
            size="sm"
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
            data-testid="actions-filter-clear"
            @click="clearFilter"
          >
            Clear filter
          </Button>
        </div>
        <ActionsTable
          v-if="callsPage.items.length > 0"
          :rows="callsPage.items"
          :turn-to="turnTo"
          :conversation-to="conversationTo"
          :class="callsStatus === 'pending' ? 'opacity-60' : ''"
        />
        <p
          v-else
          class="rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
          data-testid="actions-empty"
        >
          {{
            filtered
              ? "No calls match this filter in the range."
              : "No tool calls in the range."
          }}
        </p>
        <PaginationBar
          :shown="callsPage.items.length"
          noun="tool calls"
          :has-newer="calls.hasNewer.value"
          :has-older="callsPage.nextCursor !== null"
          @newer="calls.newer"
          @older="callsPage.nextCursor && calls.older(callsPage.nextCursor)"
        />
        <span v-if="usersStatus === 'pending'" class="sr-only">Loading</span>
      </template>
    </EnvironmentGate>
  </div>
</template>
