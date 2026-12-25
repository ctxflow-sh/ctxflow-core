<script setup lang="ts">
/** The notice of a notification that was just deleted or archived: a success notice with Undo. */
import { onBeforeUnmount, onMounted, useTemplateRef } from "vue";
import SuccessNotice from "@/components/app/SuccessNotice.vue";
import { Button } from "@/components/ui/button";
import { holdUndo, type UndoAction } from "@/composables/useUndoRows";
import {
  hiddenUntil,
  type NotificationItemData,
} from "@/lib/notification-view";

const props = defineProps<{ item: NotificationItemData; action: UndoAction }>();

defineEmits<{ undo: [] }>();

const DONE: Record<UndoAction, string> = {
  delete: "deleted",
  archive: "archived",
};

const root = useTemplateRef<HTMLElement>("root");
let release: (() => void) | undefined;
onMounted(() => {
  release = holdUndo(
    props.item.ref,
    () => root.value?.matches(":hover, :focus-within") ?? false,
  );
});
onBeforeUnmount(() => release?.());
</script>

<template>
  <li ref="root">
    <SuccessNotice
      variant="row"
      :title="`Notification ${DONE[action]}`"
      :detail="hiddenUntil(item)"
      :testid="`notification-${DONE[action]}`"
    >
      <template #action>
        <Button
          size="sm"
          variant="outline"
          class="h-7 px-2 text-xs"
          data-testid="notification-undo"
          :aria-label="`Undo ${action} of ${item.title}`"
          @click="$emit('undo')"
          >Undo</Button
        >
      </template>
    </SuccessNotice>
  </li>
</template>
