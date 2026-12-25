<script setup lang="ts">
/**
 * The banner of the notifications: the blocking notification with the highest priority, and how many others block.
 * Presentational: the layout feeds it the summary.
 */
import { RouterLink } from "vue-router";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import type { NotificationItemData } from "@/lib/notification-view";

defineProps<{ item: NotificationItemData; more: number }>();
</script>

<template>
  <Alert
    variant="destructive"
    status="destructive"
    class="flex min-h-8 flex-wrap items-center gap-x-3 gap-y-0 rounded-none border-x-0 border-t-0 border-destructive/50 px-4 py-1 text-[13px]"
    data-testid="blocking-banner"
    :data-kind="item.kind"
  >
    <div class="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2">
      <AlertTitle class="line-clamp-none min-h-0 font-medium">{{
        item.title
      }}</AlertTitle>
      <AlertDescription class="block text-[13px]">{{
        item.body
      }}</AlertDescription>
    </div>
    <div class="flex shrink-0 items-center gap-2">
      <RouterLink
        v-if="more > 0"
        to="/notifications"
        class="text-xs font-medium underline underline-offset-2"
        data-testid="blocking-banner-more"
        >+{{ more }} more</RouterLink
      >
      <Button
        v-if="item.link && item.actionLabel"
        as-child
        size="sm"
        variant="outline"
        class="h-6 px-2 text-xs"
      >
        <RouterLink :to="item.link" data-testid="blocking-banner-action">{{
          item.actionLabel
        }}</RouterLink>
      </Button>
    </div>
  </Alert>
</template>
