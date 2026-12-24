<script setup lang="ts">
/** The rows of a list of notifications, with its loading, error and empty states. */
import NotificationItem from "@/components/app/NotificationItem.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useClientNow } from "@/composables/useClientNow";
import { useNotificationActions } from "@/composables/useNotifications";
import { errorMessage } from "@/lib/errors";
import type { NotificationItemData } from "@/lib/notification-view";

defineProps<{
  items: readonly NotificationItemData[];
  pending: boolean;
  error: unknown;
  emptyText: string;
}>();

defineEmits<{ retry: []; navigate: [] }>();

const now = useClientNow();
const { setRead, setArchived, remove } = useNotificationActions();
</script>

<template>
  <div
    v-if="pending && !error"
    class="flex flex-col gap-2 p-3"
    aria-busy="true"
    data-testid="notifications-loading"
  >
    <Skeleton class="h-10 w-full" />
    <Skeleton class="h-10 w-full" />
  </div>
  <div
    v-else-if="error"
    class="flex flex-col items-start gap-2 p-3"
    data-testid="notifications-error"
  >
    <p role="alert" class="text-sm text-destructive">
      {{ errorMessage(error, "Could not load the notifications.") }}
    </p>
    <Button size="sm" variant="outline" @click="$emit('retry')">Retry</Button>
  </div>
  <p
    v-else-if="items.length === 0"
    class="px-3 py-6 text-center text-sm text-muted-foreground"
    data-testid="notifications-empty"
  >
    {{ emptyText }}
  </p>
  <ul v-else>
    <NotificationItem
      v-for="item in items"
      :key="item.ref"
      :item="item"
      :now="now"
      @read="setRead(item.ref, $event)"
      @archive="setArchived(item.ref, $event)"
      @delete="remove(item.ref)"
      @navigate="$emit('navigate')"
    />
  </ul>
</template>
