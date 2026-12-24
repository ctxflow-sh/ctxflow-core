<script setup lang="ts">
/**
 * The rows of a list of notifications, with its loading, error and empty states. A deleted or archived row turns into
 * an Undo notice, and the focus moves on when a row leaves.
 */
import { until } from "@vueuse/core";
import { computed, nextTick, ref, useTemplateRef } from "vue";
import NotificationItem from "@/components/app/NotificationItem.vue";
import NotificationUndo from "@/components/app/NotificationUndo.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useClientNow } from "@/composables/useClientNow";
import { useNotificationActions } from "@/composables/useNotifications";
import {
  useUndoRows,
  type ListView,
  type UndoAction,
} from "@/composables/useUndoRows";
import { errorMessage } from "@/lib/errors";
import type { NotificationItemData } from "@/lib/notification-view";

const props = defineProps<{
  items: readonly NotificationItemData[];
  pending: boolean;
  error: unknown;
  emptyText: string;
  /** The box and the filters of `items`. */
  view: ListView;
}>();

const emit = defineEmits<{
  retry: [];
  navigate: [];
  /** No row is left to take the focus: the heading of the list should. */
  emptied: [];
}>();

/** How long Undo waits for the restored row before it drops the notice anyway. */
const RESTORED_WAIT_MS = 5_000;

const now = useClientNow();
const { setRead, setArchived, remove, restore } = useNotificationActions();
const { rows, hide, unhide, returnsHere } = useUndoRows(
  computed(() => props.items),
  () => props.view,
);
const empty = computed(() => rows.value.every((row) => row.undo !== null));
const root = useTemplateRef<HTMLElement>("root");

/** The refs of the rows that hold a notification, in order; the notice of `also` counts as one. */
function present(also?: string): string[] {
  const refs = rows.value
    .filter((row) => row.undo === null || row.item.ref === also)
    .map((row) => row.item.ref);
  return [...new Set(refs)];
}

/** Focuses the row after `ref` in `order`, else the one before it, else `otherwise`, else the heading. */
function focusNext(
  ref: string,
  order: readonly string[],
  otherwise?: string,
): void {
  const at = order.indexOf(ref);
  const target = order[at + 1] ?? order[at - 1] ?? otherwise;
  if (target === undefined) return emit("emptied");
  root.value
    ?.querySelector<HTMLElement>(`[data-ref="${CSS.escape(target)}"]`)
    ?.focus();
}

async function onRead(ref: string, read: boolean): Promise<void> {
  const order = present();
  if ((await setRead(ref, read)) && read && props.view.unread) {
    focusNext(ref, order);
  }
}

/** What the live region says; emptied before each action, so the same words are said again. */
const announced = ref("");

/** Deletes or archives `item`, which stays as an Undo notice for a while. */
async function putAway(
  item: NotificationItemData,
  action: UndoAction,
): Promise<void> {
  const order = present();
  announced.value = "";
  const done = () => {
    hide(item, action);
    const what = action === "delete" ? "deleted" : "archived";
    announced.value = `Notification ${what}: ${item.title}`;
  };
  const worked = await (action === "delete"
    ? remove(item.ref, done)
    : setArchived(item.ref, true, done));
  if (worked) focusNext(item.ref, order);
}

async function onArchive(
  item: NotificationItemData,
  archived: boolean,
): Promise<void> {
  if (archived) return putAway(item, "archive");
  const order = present();
  if (await setArchived(item.ref, false, () => unhide(item.ref))) {
    focusNext(item.ref, order);
  }
}

/** The ref being brought back, so a second click on Undo sends nothing. */
const restoring = ref<string | null>(null);

async function onUndo(
  item: NotificationItemData,
  action: UndoAction,
): Promise<void> {
  if (restoring.value === item.ref) return;
  restoring.value = item.ref;
  announced.value = "";
  const order = present(item.ref);
  const worked = await (action === "delete"
    ? restore(item.ref)
    : setArchived(item.ref, false));
  if (worked) {
    const here = returnsHere(item.ref);
    if (here) {
      // The list that was read again reaches the props after the request: the notice stays until the row is there.
      await until(() => props.items.some((row) => row.ref === item.ref)).toBe(
        true,
        { timeout: RESTORED_WAIT_MS },
      );
    }
    unhide(item.ref);
    announced.value =
      action === "delete"
        ? `Notification restored: ${item.title}`
        : `Notification moved back to the inbox: ${item.title}`;
    await nextTick();
    focusNext(item.ref, order, here ? item.ref : undefined);
  }
  restoring.value = null;
}
</script>

<template>
  <div ref="root">
    <p class="sr-only" role="status">{{ announced }}</p>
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
    <template v-else>
      <ul v-if="rows.length > 0">
        <template
          v-for="row in rows"
          :key="`${row.undo ?? 'row'}:${row.item.ref}`"
        >
          <NotificationUndo
            v-if="row.undo"
            :item="row.item"
            :action="row.undo"
            @undo="onUndo(row.item, row.undo)"
          />
          <NotificationItem
            v-else
            :item="row.item"
            :now="now"
            @read="onRead(row.item.ref, $event)"
            @archive="onArchive(row.item, $event)"
            @delete="putAway(row.item, 'delete')"
            @navigate="$emit('navigate')"
          />
        </template>
      </ul>
      <p
        v-if="empty"
        class="px-3 py-6 text-center text-sm text-muted-foreground"
        data-testid="notifications-empty"
      >
        {{ emptyText }}
      </p>
    </template>
  </div>
</template>
