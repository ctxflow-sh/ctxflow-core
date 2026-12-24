import { computed, ref, type Ref } from "vue";
import type { NotificationItemData } from "@/lib/notification-view";

/** A row of a list of notifications: the notification, or the notice that it was deleted. */
export interface NotificationRow {
  item: NotificationItemData;
  deleted: boolean;
}

/** The rows of `items`, with each notification hidden by `hide` kept in its place as a deleted one. */
export function useUndoRows(items: Ref<readonly NotificationItemData[]>) {
  const hidden = ref<{ item: NotificationItemData; at: number }[]>([]);
  const rows = computed<NotificationRow[]>(() => {
    const gone = new Set(hidden.value.map((entry) => entry.item.ref));
    const out = items.value
      .filter((item) => !gone.has(item.ref))
      .map((item) => ({ item, deleted: false }));
    // In the order they were hidden, so each index means what it did then.
    for (const { item, at } of hidden.value) {
      out.splice(at, 0, { item, deleted: true });
    }
    return out;
  });
  function hide(item: NotificationItemData): void {
    const at = rows.value.findIndex((row) => row.item.ref === item.ref);
    if (at >= 0) hidden.value = [...hidden.value, { item, at }];
  }
  function unhide(itemRef: string): void {
    hidden.value = hidden.value.filter((entry) => entry.item.ref !== itemRef);
  }
  return { rows, hide, unhide };
}
