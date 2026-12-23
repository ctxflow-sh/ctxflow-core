<script setup lang="ts">
/**
 * A turn by its ref. A turn of a conversation redirects to the conversation with that turn selected
 * (`conversations/:ref?turn=`). A turn with no conversation (a pipeline step's agent run, a lone call)
 * has no list of turns to show, so it keeps this URL and renders the same turn and panel blocks
 * without the list.
 */
import EdgePage from "@/components/app/EdgePage.vue";
import { computed, watch } from "vue";
import { useRoute, useRouter, type LocationQueryRaw } from "vue-router";
import QueryState from "@/components/app/QueryState.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import TurnBlocks from "@/components/views/TurnBlocks.vue";
import { Skeleton } from "@/components/ui/skeleton";
import {
  pageFailure,
  useEnvironmentView,
} from "@/composables/useEnvironmentView";
import { provideAnnotationDrafts } from "@/composables/useAnnotationDrafts";
import { useTurnDetail } from "@/composables/useTurnDetail";

const view = useEnvironmentView();
provideAnnotationDrafts();
const route = useRoute();
const router = useRouter();
const turnRef = String(route.params.turnRef);
const { data: detail, error, isPending } = useTurnDetail(turnRef);
const failure = pageFailure(view, error);
const conversationRef = computed(() => detail.value?.conversationRef ?? null);

/** The query of the new URL: the old `?chain=` link opens the lineage panel on that item. */
function redirectQuery(): LocationQueryRaw {
  const { chain, ...rest } = route.query;
  return {
    ...rest,
    turn: turnRef,
    ...(typeof chain === "string" ? { panel: "lineage", item: chain } : {}),
  };
}
watch(
  conversationRef,
  (ref) => {
    if (ref === null) return;
    void router.replace({
      path: view.pathOf(`conversations/${ref}`),
      query: redirectQuery(),
    });
  },
  { immediate: true },
);
</script>

<template>
  <EdgePage workspace>
    <QueryState
      :pending="
        view.pending.value ||
        (view.ready.value && isPending) ||
        conversationRef !== null
      "
      :error="failure"
      @retry="view.reload()"
    >
      <template #loading>
        <div
          class="flex min-h-0 flex-1 flex-col gap-3 p-4"
          data-testid="turn-loading"
        >
          <Skeleton class="h-7 w-2/5" />
          <Skeleton class="h-40 w-full" />
        </div>
      </template>
      <EnvironmentGate
        :state="view.state.value"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="view.recheck"
      >
        <TurnBlocks :turn-ref="turnRef" />
      </EnvironmentGate>
    </QueryState>
  </EdgePage>
</template>
