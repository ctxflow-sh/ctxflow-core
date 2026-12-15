<script setup lang="ts">
/**
 * End-user data of one project: search by end-user ID, see what exists per
 * environment and erase it with a 7-day grace period. The component is presentational; this page
 * runs the three requests.
 */
import { Lock } from "@lucide/vue";
import { useMutation, useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { RouterLink, useRoute } from "vue-router";
import { toast } from "vue-sonner";
import EndUserData from "@/components/app/EndUserData.vue";
import { useOrgRole } from "@/composables/useOrgRole";
import { PURGE_GRACE_DAYS } from "@/lib/account-data";
import { errorMessage } from "@/lib/errors";
import { orpc } from "@/lib/orpc";
import type { EndUserSearchResult } from "#shared/end-user-erasure";

const id = String(useRoute().params.id);
useTitle("End-user data · ctxflow");

const { can, role } = useOrgRole();
const canErase = computed(() => can({ project: ["erase"] }));
/** The role is known and lacks the erase permission: the page shows no form (null = still loading). */
const noAccess = computed(() => role.value !== null && !canErase.value);

const result = ref<EndUserSearchResult | null>(null);
const cancellingId = ref<string | null>(null);

// Only owners and admins may list them (the route needs the erase permission).
const erasuresQuery = useQuery(
  computed(() => ({
    ...orpc.projectEnvironments.endUsers.erasures.queryOptions({
      input: { projectId: id },
    }),
    enabled: canErase.value,
  })),
);
const pendingList = erasuresQuery.data;
const pendingError = erasuresQuery.error;
watch(pendingError, (e) => {
  if (e) toast.error(errorMessage(e, "Could not load the pending erasures."));
});
/** Reads the pending erasures again. */
async function refreshPending(): Promise<void> {
  await erasuresQuery.refetch();
}

const searchUser = useMutation(
  orpc.projectEnvironments.endUsers.search.mutationOptions(),
);
const eraseUser = useMutation(
  orpc.projectEnvironments.endUsers.erase.mutationOptions(),
);
const cancelUser = useMutation(
  orpc.projectEnvironments.endUsers.cancel.mutationOptions(),
);
const searching = computed(() => searchUser.isPending.value);
const erasing = computed(() => eraseUser.isPending.value);
const cancelling = computed(() => cancelUser.isPending.value);

/** Runs one request; a failure shows its message and gives null. */
async function attempt<T>(
  run: () => Promise<T>,
  failure: string,
): Promise<T | null> {
  try {
    return await run();
  } catch (e) {
    toast.error(errorMessage(e, failure));
    return null;
  }
}

async function search(userId: string): Promise<void> {
  const found = await attempt(
    () => searchUser.mutateAsync({ projectId: id, userId }),
    "Could not search for this user.",
  );
  if (found !== null) result.value = found;
}

async function erase(userId: string): Promise<void> {
  const done = await attempt(
    () => eraseUser.mutateAsync({ projectId: id, userId }),
    "Could not erase the data of this user.",
  );
  if (done === null) return;
  toast.success(
    `The data is hidden and will be erased for good in ${PURGE_GRACE_DAYS} days.`,
  );
  await Promise.all([search(userId), refreshPending()]);
}

async function cancelErase(userId: string): Promise<void> {
  cancellingId.value = userId;
  const done = await attempt(
    () => cancelUser.mutateAsync({ projectId: id, userId }),
    "Could not cancel the erasure.",
  );
  cancellingId.value = null;
  if (done === null) return;
  toast.success("The erasure was cancelled. The data is being rebuilt.");
  // Keep the search view consistent only when it shows the user that was cancelled.
  await Promise.all([
    result.value?.userId === userId ? search(userId) : Promise.resolve(),
    refreshPending(),
  ]);
}
</script>

<template>
  <section class="mx-auto flex max-w-3xl flex-col gap-6">
    <div>
      <RouterLink
        :to="`/projects/${encodeURIComponent(id)}`"
        class="text-sm text-muted-foreground hover:underline"
        >Project</RouterLink
      >
      <h1
        class="text-2xl font-semibold tracking-[-0.02em]"
        data-testid="end-users-title"
      >
        End-user data
      </h1>
    </div>
    <div
      v-if="noAccess"
      class="mx-auto flex max-w-md flex-col items-center gap-3 rounded-xl border border-dashed border-border px-6 py-12 text-center"
      role="status"
      data-testid="end-users-no-access"
    >
      <span
        class="flex size-11 items-center justify-center rounded-full border border-border bg-card text-muted-foreground"
      >
        <Lock class="size-5" aria-hidden="true" />
      </span>
      <h2 class="text-lg font-semibold tracking-[-0.01em]">No access</h2>
      <p class="text-sm text-muted-foreground">
        Only an owner or an admin can search or erase end-user data.
      </p>
    </div>
    <EndUserData
      v-else-if="canErase"
      :result="result"
      :pending="result?.pending ?? null"
      :erasures="pendingList?.erasures ?? null"
      :erasures-failed="pendingError !== undefined && pendingError !== null"
      :cancelling-id="cancellingId"
      :searching="searching"
      :erasing="erasing"
      :cancelling="cancelling"
      can-erase
      @retry-erasures="refreshPending"
      @search="search"
      @erase="erase"
      @cancel-erase="cancelErase"
    />
  </section>
</template>
