<script setup lang="ts">
/** A conversation opens on the timeline of its first turn. */
import { z } from "zod";
import ViewError from "@/components/views/ViewError.vue";
import { isAbort, isNotFound } from "@/lib/errors";
import ViewHeader from "@/components/views/ViewHeader.vue";

const view = await useEnvironmentView();
const route = useRoute();
const parsed = z.coerce
  .number()
  .int()
  .positive()
  .safeParse(route.params.conversationId);
if (!parsed.success) {
  throw createError({
    statusCode: 404,
    statusMessage: "Conversation not found",
    fatal: true,
  });
}
const {
  data: turns,
  error,
  refresh,
} = await useFetch(
  `/api/environments/${encodeURIComponent(view.environmentId)}/conversations/${parsed.data}/turns`,
  { query: { limit: 1 } },
);
if (isNotFound(error.value)) {
  throw createError({
    statusCode: 404,
    statusMessage: "Conversation not found",
    fatal: true,
  });
}
const first = computed(() => turns.value?.items[0]);
/** Opens the first turn; also after a retry that succeeds. */
async function openFirst(): Promise<void> {
  if (first.value !== undefined) {
    await navigateTo(view.pathOf(`turns/${first.value.id}`), { replace: true });
  }
}
await openFirst();
watch(first, () => void openFirst());
useHead({ title: "Conversation · ctxflow" });
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader
      :eyebrow="`Observe · ${view.environment.slug}`"
      title="Conversation"
    />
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
      <NuxtLink
        :to="view.pathOf('conversations')"
        class="text-primary underline-offset-4 hover:underline"
        >Back to conversations</NuxtLink
      >
    </p>
  </div>
</template>
