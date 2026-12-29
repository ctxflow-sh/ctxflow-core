import {
  computed,
  shallowRef,
  toValue,
  type MaybeRefOrGetter,
  type Ref,
} from "vue";
import { useSession } from "@/composables/useSession";
import type {
  NotificationItemData,
  NotificationSeverity,
} from "@/lib/notification-view";

/** What can be undone. */
export type UndoAction = "delete" | "archive";

/** What a list of notifications shows: its box and filters. */
export interface ListView {
  box: "inbox" | "archived";
  severity?: NotificationSeverity;
  unread?: boolean;
}

/** A row of a list of notifications: a notification, or the Undo notice of what was done with one. */
export interface NotificationRow {
  item: NotificationItemData;
  undo: UndoAction | null;
}

/** An action that can still be undone. */
interface Pending {
  item: NotificationItemData;
  action: UndoAction;
  /** Whose list it happened in: the user and the active organization. */
  viewer: string;
  box: ListView["box"];
  /** The refs of the rows that were above the item. */
  above: readonly string[];
}

const UNDO_MS = 10_000;

// Outside any component: a notice keeps its time when the tab or the filters change and the panel is closed.
const pending = shallowRef<readonly Pending[]>([]);
const timers = new Map<string, ReturnType<typeof setTimeout>>();
/** For each ref, whether the pointer or the focus is on one of its notices on screen. */
const holders = new Map<string, Set<() => boolean>>();

function drop(itemRef: string): void {
  clearTimeout(timers.get(itemRef));
  timers.delete(itemRef);
  pending.value = pending.value.filter((entry) => entry.item.ref !== itemRef);
}

function arm(itemRef: string): void {
  timers.set(
    itemRef,
    setTimeout(() => {
      // It does not leave under the hand.
      const held = [...(holders.get(itemRef) ?? [])].some((is) => is());
      if (held) arm(itemRef);
      else drop(itemRef);
    }, UNDO_MS),
  );
}

/** Keeps the notice of `itemRef` while `held` says so; returns what releases it. */
export function holdUndo(itemRef: string, held: () => boolean): () => void {
  const set = holders.get(itemRef) ?? new Set();
  holders.set(itemRef, set.add(held));
  return () => {
    set.delete(held);
    if (set.size === 0) holders.delete(itemRef);
  };
}

/** Whether the item of `entry` belongs to what `view` shows. */
function inView(entry: Pending, view: ListView): boolean {
  const { severity, read } = entry.item;
  return (
    entry.box === view.box &&
    (view.severity === undefined || severity === view.severity) &&
    !(view.unread === true && read)
  );
}

/** A deleted item is in no list; an archived one is in the archived box, with its notice beside it. */
function replacesItem(entry: Pending, view: ListView): boolean {
  return entry.action === "delete" || view.box === "inbox";
}

/** Where the notice of `entry` goes among `rows`: at its item, or at the top when the view does not have it. */
function placeOf(
  entry: Pending,
  view: ListView,
  rows: readonly NotificationRow[],
): number {
  if (!replacesItem(entry, view)) {
    const at = rows.findIndex(
      (row) => row.undo === null && row.item.ref === entry.item.ref,
    );
    return Math.max(at, 0);
  }
  if (!inView(entry, view)) return 0;
  // Under the lowest row that was above it: a position by number would move as other rows leave.
  return rows.findLastIndex((row) => entry.above.includes(row.item.ref)) + 1;
}

/** The rows of `items` as `view` shows them, with the Undo notices that are pending. */
export function useUndoRows(
  items: Ref<readonly NotificationItemData[]>,
  view: MaybeRefOrGetter<ListView>,
) {
  const session = useSession();
  const viewer = computed(() =>
    JSON.stringify([
      session.value?.user.id ?? null,
      session.value?.session.activeOrganizationId ?? null,
    ]),
  );
  const rows = computed<NotificationRow[]>(() => {
    const shown = toValue(view);
    const mine = pending.value.filter((entry) => entry.viewer === viewer.value);
    const gone = new Set(
      mine
        .filter((entry) => replacesItem(entry, shown))
        .map((entry) => entry.item.ref),
    );
    const out: NotificationRow[] = items.value
      .filter((item) => !gone.has(item.ref))
      .map((item) => ({ item, undo: null }));
    for (const entry of mine) {
      const row = { item: entry.item, undo: entry.action };
      out.splice(placeOf(entry, shown, out), 0, row);
    }
    return out;
  });
  /** Keeps `action` on `item` undoable for a while, where the item is now. */
  function hide(item: NotificationItemData, action: UndoAction): void {
    drop(item.ref);
    const at = rows.value.findIndex((row) => row.item.ref === item.ref);
    const above = rows.value.slice(0, at).map((row) => row.item.ref);
    const { box } = toValue(view);
    const entry = { item, action, viewer: viewer.value, box, above };
    pending.value = [...pending.value, entry];
    arm(item.ref);
  }
  /** Whether undoing the notice of `itemRef` brings the item back to this list. */
  function returnsHere(itemRef: string): boolean {
    return pending.value.some(
      (entry) => entry.item.ref === itemRef && inView(entry, toValue(view)),
    );
  }
  return { rows, hide, unhide: drop, returnsHere };
}
