<script setup lang="ts">
/** A conversation opens on the timeline of its first turn. */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import QueryState from "@/components/app/QueryState.vue";
import ViewError from "@/components/views/ViewError.vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { isAbort, isNotFound } from "@/lib/errors";
import { orpc } from "@/lib/orpc";
import ViewHeader from "@/components/views/ViewHeader.vue";

const view = useEnvironmentView();
const route = useRoute();
const router = useRouter();
const conversationRef = String(route.params.conversationRef);
const {
  data: turns,
  error,
  isPending,
  refetch: refresh,
} = useQuery(
  computed(() => ({
    ...orpc.envActivity.conversations.turns.queryOptions({
      input: {
        environmentId: view.environmentId,
        conversationRef,
        limit: 1,
      },
    }),
    enabled: view.ready.value,
  })),
);
const first = computed(() => turns.value?.items[0]);
/** Opens the first turn; also after a retry that succeeds. */
async function openFirst(): Promise<void> {
  if (first.value !== undefined) {
    await router.replace(view.pathOf(`turns/${first.value.ref}`));
  }
}
watch(first, () => void openFirst(), { immediate: true });
/** A conversation that does not exist is a 404 of the whole page, like an unknown environment. */
const failure = computed<unknown>(
  () => view.error.value ?? (isNotFound(error.value) ? error.value : null),
);
useTitle("Conversation · ctxflow");
</script>

<template>
  <QueryState
    :pending="
      view.pending.value ||
      (view.ready.value && isPending) ||
      first !== undefined
    "
    :error="failure"
    @retry="view.reload()"
  >
    <div class="mx-auto max-w-6xl">
      <ViewHeader title="Conversation" />
      <ViewError
        v-if="error && !isAbort(error)"
        what="the conversation"
        @retry="refresh()"
      />
      <p
        v-else
        class="rounded-lg border border-dashed border-border p-10 text-center text-sm text-muted-foreground"
        data-testid="conversation-no-turns"
      >
        This conversation has no turns yet.
        <RouterLink
          :to="view.pathOf('conversations')"
          class="text-primary underline-offset-4 hover:underline"
          >Back to conversations</RouterLink
        >
      </p>
    </div>
  </QueryState>
</template>
