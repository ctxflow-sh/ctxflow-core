<script setup lang="ts">
/**
 * End-user data of one project (ADR-021, M25 T6): search by `user.id`, see what exists per
 * environment and erase it with a 7-day grace period. The component is presentational; this page
 * runs the three requests.
 */
import { toast } from "vue-sonner";
import EndUserData from "@/components/app/EndUserData.vue";
import { errorMessage } from "@/lib/errors";
import type {
  EndUserErasureResult,
  EndUserSearchResult,
} from "#shared/end-user-erasure";

const id = String(useRoute().params.id);
const base = `/api/projects/${encodeURIComponent(id)}/end-users`;
useHead({ title: "End-user data · ctxflow" });

const { can } = useOrgRole();
const canErase = computed(() => can({ project: ["erase"] }));

const result = ref<EndUserSearchResult | null>(null);
const searching = ref(false);
const erasing = ref(false);
const cancelling = ref(false);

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

const post = (path: string, userId: string) => ({
  method: "POST" as const,
  body: { userId },
  path: `${base}/${path}`,
});

async function search(userId: string): Promise<void> {
  searching.value = true;
  const request = post("search", userId);
  const found = await attempt(
    () =>
      $fetch<EndUserSearchResult>(request.path, {
        method: request.method,
        body: request.body,
      }),
    "Could not search for this user.",
  );
  if (found !== null) result.value = found;
  searching.value = false;
}

async function erase(userId: string): Promise<void> {
  erasing.value = true;
  const request = post("erase", userId);
  const done = await attempt(
    () =>
      $fetch<EndUserErasureResult>(request.path, {
        method: request.method,
        body: request.body,
      }),
    "Could not erase the data of this user.",
  );
  erasing.value = false;
  if (done === null) return;
  toast.success("The data is hidden and will be erased for good in 7 days.");
  await search(userId);
}

async function cancelErase(userId: string): Promise<void> {
  cancelling.value = true;
  const request = post("erase/cancel", userId);
  const done = await attempt(
    () =>
      $fetch<EndUserErasureResult>(request.path, {
        method: request.method,
        body: request.body,
      }),
    "Could not cancel the erasure.",
  );
  cancelling.value = false;
  if (done === null) return;
  toast.success("The erasure was cancelled. The data is being rebuilt.");
  await search(userId);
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
    <EndUserData
      :result="result"
      :pending="result?.pending ?? null"
      :searching="searching"
      :erasing="erasing"
      :cancelling="cancelling"
      :can-erase="canErase"
      @search="search"
      @erase="erase"
      @cancel-erase="cancelErase"
    />
  </section>
</template>
