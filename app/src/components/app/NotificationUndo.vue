<script setup lang="ts">
/** The row of a notification that was just deleted: a success notice with Undo, gone after a while. */
import { useTimeoutFn } from "@vueuse/core";
import { useTemplateRef } from "vue";
import SuccessNotice from "@/components/app/SuccessNotice.vue";
import { Button } from "@/components/ui/button";
import {
  hiddenUntil,
  type NotificationItemData,
} from "@/lib/notification-view";

const SHOWN_MS = 10_000;

defineProps<{ item: NotificationItemData }>();

const emit = defineEmits<{ undo: []; expire: [] }>();

const root = useTemplateRef<HTMLElement>("root");
// It stays while the pointer or the focus is on it: it does not leave under the hand.
const { start } = useTimeoutFn(() => {
  if (root.value?.matches(":hover, :focus-within")) start();
  else emit("expire");
}, SHOWN_MS);
</script>

<template>
  <li ref="root">
    <SuccessNotice
      variant="row"
      title="Notification deleted"
      :detail="hiddenUntil(item)"
      testid="notification-deleted"
    >
      <template #action>
        <Button
          size="sm"
          variant="outline"
          class="h-7 px-2 text-xs"
          data-testid="notification-undo"
          :aria-label="`Undo delete of ${item.title}`"
          @click="emit('undo')"
          >Undo</Button
        >
      </template>
    </SuccessNotice>
  </li>
</template>
