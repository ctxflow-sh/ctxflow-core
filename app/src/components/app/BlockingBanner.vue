<script setup lang="ts">
/**
 * The banner of the notifications: the blocking notification with the highest priority, and how many others block.
 * Presentational: the layout feeds it the summary.
 */
import { RouterLink } from "vue-router";
import NotificationAction from "@/components/app/NotificationAction.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import type { NotificationItemData } from "@/lib/notification-view";

defineProps<{ item: NotificationItemData; more: number }>();
</script>

<template>
  <Alert
    variant="destructive"
    status="destructive"
    class="flex min-h-8 items-center gap-x-3 rounded-none border-x-0 border-t-0 border-destructive px-4 py-1 text-[13px]"
    data-testid="blocking-banner"
    :data-kind="item.kind"
  >
    <!-- Beside the dot, so actions that wrap to their own row line up with the text. -->
    <div class="flex min-w-0 flex-1 flex-wrap items-center gap-x-3">
      <div
        class="flex min-w-0 flex-[1_1_16rem] flex-wrap items-baseline gap-x-2"
      >
        <AlertTitle class="line-clamp-none min-h-0 font-medium">{{
          item.title
        }}</AlertTitle>
        <AlertDescription class="block text-[13px]">{{
          item.body
        }}</AlertDescription>
      </div>
      <div class="flex flex-wrap items-center gap-2 py-0.5">
        <RouterLink
          v-if="more > 0"
          to="/notifications"
          class="inline-flex h-6 items-center text-xs font-medium underline underline-offset-2"
          data-testid="blocking-banner-more"
          >+{{ more }} more</RouterLink
        >
        <NotificationAction
          v-for="action in item.actions"
          :key="action.label"
          :action="action"
          testid="blocking-banner-action"
        />
      </div>
    </div>
  </Alert>
</template>
