<script setup lang="ts">
/** A conversation opens on the timeline of its first turn. */
import { z } from "zod";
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
const { data: turns, error } = await useFetch(
  `/api/environments/${encodeURIComponent(view.environmentId)}/conversations/${parsed.data}/turns`,
  { query: { limit: 1 } },
);
if (error.value) {
  throw createError({
    statusCode: error.value.statusCode,
    statusMessage: "Conversation not found",
    fatal: true,
  });
}
const first = turns.value?.items[0];
if (first !== undefined) {
  await navigateTo(view.pathOf(`turns/${first.id}`), { replace: true });
}
useHead({ title: "Conversation · ctxflow" });
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader
      :eyebrow="`Observe · ${view.environment.slug}`"
      title="Conversation"
    />
    <p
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
