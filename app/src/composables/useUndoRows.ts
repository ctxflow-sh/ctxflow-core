import { computed, ref, type Ref } from "vue";
import type { NotificationItemData } from "@/lib/notification-view";

/** A row of a list of notifications: the notification, or the notice that it was deleted. */
export interface NotificationRow {
  item: NotificationItemData;
  deleted: boolean;
}

/** A hidden notification and the refs of the rows that were above it when it was hidden. */
interface Hidden {
  item: NotificationItemData;
  above: readonly string[];
}

/** The rows of `items`, with each notification hidden by `hide` kept in its place as a deleted one. */
export function useUndoRows(items: Ref<readonly NotificationItemData[]>) {
  const hidden = ref<Hidden[]>([]);
  const rows = computed<NotificationRow[]>(() => {
    const gone = new Set(hidden.value.map((entry) => entry.item.ref));
    const out = items.value
      .filter((item) => !gone.has(item.ref))
      .map((item) => ({ item, deleted: false }));
    // Under the lowest row that was above it: a position by number would move as other rows leave.
    for (const { item, above } of hidden.value) {
      const at = out.findLastIndex((row) => above.includes(row.item.ref)) + 1;
      out.splice(at, 0, { item, deleted: true });
    }
    return out;
  });
  function hide(item: NotificationItemData): void {
    const at = rows.value.findIndex((row) => row.item.ref === item.ref);
    if (at < 0) return;
    const above = rows.value.slice(0, at).map((row) => row.item.ref);
    hidden.value = [...hidden.value, { item, above }];
  }
  function unhide(itemRef: string): void {
    hidden.value = hidden.value.filter((entry) => entry.item.ref !== itemRef);
  }
  return { rows, hide, unhide };
}
