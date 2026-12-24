<script setup lang="ts">
/** What the bell opens: the first notifications of the inbox. Mounted while open, so each opening reads again. */
import { computed, useTemplateRef } from "vue";
import { RouterLink } from "vue-router";
import NotificationList from "@/components/app/NotificationList.vue";
import { Button } from "@/components/ui/button";
import {
  useNotificationActions,
  useNotificationList,
} from "@/composables/useNotifications";

const SHOWN = 10;

defineEmits<{ close: [] }>();

const { items, pending, error, refetch } = useNotificationList({
  limit: SHOWN,
});
const first = computed(() => items.value.slice(0, SHOWN));
const { readAll } = useNotificationActions();
const heading = useTemplateRef("heading");
</script>

<template>
  <div class="flex min-h-0 flex-1 flex-col" data-testid="notification-panel">
    <div
      class="flex shrink-0 items-center gap-2 border-b border-border py-2 pr-10 pl-3 md:pr-3"
    >
      <h2
        ref="heading"
        class="flex-1 text-sm font-semibold outline-none focus-visible:ring-2 focus-visible:ring-ring"
        tabindex="-1"
      >
        Notifications
      </h2>
      <Button
        size="sm"
        variant="ghost"
        class="h-7 px-2 text-xs"
        data-testid="notifications-mark-all-read"
        @click="readAll"
        >Mark all as read</Button
      >
    </div>
    <div class="min-h-0 flex-1 overflow-y-auto">
      <NotificationList
        :items="first"
        :view="{ box: 'inbox' }"
        :pending="pending"
        :error="error"
        empty-text="No notifications."
        @retry="refetch"
        @navigate="$emit('close')"
        @emptied="heading?.focus()"
      />
    </div>
    <RouterLink
      to="/notifications"
      class="shrink-0 border-t border-border px-3 py-2.5 text-center text-sm font-medium text-primary hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none focus-visible:ring-inset"
      data-testid="notifications-view-all"
      @click="$emit('close')"
      >View all</RouterLink
    >
  </div>
</template>
