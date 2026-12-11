<script setup lang="ts">
/**
 * End-user data of one project (ADR-021): search by end-user ID, see what exists per
 * environment and erase it with a 7-day grace period. The component is presentational; this page
 * runs the three requests.
 */
import { Lock } from "@lucide/vue";
import { toast } from "vue-sonner";
import EndUserData from "@/components/app/EndUserData.vue";
import { PURGE_GRACE_DAYS } from "@/lib/account-data";
import { errorMessage } from "@/lib/errors";
import type {
  EndUserErasureResult,
  EndUserSearchResult,
  PendingErasureList,
} from "#shared/end-user-erasure";

const id = String(useRoute().params.id);
const base = `/api/projects/${encodeURIComponent(id)}/end-users`;
useHead({ title: "End-user data · ctxflow" });

const { can, role } = useOrgRole();
const canErase = computed(() => can({ project: ["erase"] }));
/** The role is known and lacks the erase permission: the page shows no form (null = still loading). */
const noAccess = computed(() => role.value !== null && !canErase.value);

const result = ref<EndUserSearchResult | null>(null);
const searching = ref(false);
const erasing = ref(false);
const cancelling = ref(false);
const cancellingId = ref<string | null>(null);

// Only owners and admins may list them (the route needs the erase permission).
const {
  data: pendingList,
  error: pendingError,
  refresh: refreshPending,
} = useFetch<PendingErasureList>(`${base}/erasures`, {
  key: `end-user-erasures-${id}`,
  server: false,
  immediate: false,
});
watch(
  canErase,
  (allowed) => {
    if (allowed) void refreshPending();
  },
  { immediate: true },
);
watch(pendingError, (e) => {
  if (e) toast.error(errorMessage(e, "Could not load the pending erasures."));
});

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

/** The options of a POST of the user id to one end-user route. */
const post = (userId: string) => ({
  method: "POST" as const,
  body: { userId },
});

async function search(userId: string): Promise<void> {
  searching.value = true;
  const found = await attempt(
    () => $fetch<EndUserSearchResult>(`${base}/search`, post(userId)),
    "Could not search for this user.",
  );
  if (found !== null) result.value = found;
  searching.value = false;
}

async function erase(userId: string): Promise<void> {
  erasing.value = true;
  const done = await attempt(
    () => $fetch<EndUserErasureResult>(`${base}/erase`, post(userId)),
    "Could not erase the data of this user.",
  );
  erasing.value = false;
  if (done === null) return;
  toast.success(
    `The data is hidden and will be erased for good in ${PURGE_GRACE_DAYS} days.`,
  );
  await Promise.all([search(userId), refreshPending()]);
}

async function cancelErase(userId: string): Promise<void> {
  cancelling.value = true;
  cancellingId.value = userId;
  const done = await attempt(
    () => $fetch<EndUserErasureResult>(`${base}/erase/cancel`, post(userId)),
    "Could not cancel the erasure.",
  );
  cancelling.value = false;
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
      <NuxtLink
        :to="`/projects/${encodeURIComponent(id)}`"
        class="text-sm text-muted-foreground hover:underline"
        >Project</NuxtLink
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
