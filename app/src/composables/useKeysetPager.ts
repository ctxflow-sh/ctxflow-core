import { ref, computed } from "vue";

/** Where a keyset pager stands: the cursor of the page and the cursors that led to it. */
export interface KeysetPosition {
  cursor: string | undefined;
  trail: (string | undefined)[];
}

/**
 * Newer / older navigation over a keyset (cursor) API: the cursor of the current page and the
 * cursors that led to it. `reset` goes back to the newest page (use it when a filter changes).
 */
export function useKeysetPager() {
  const cursor = ref<string | undefined>(undefined);
  const trail = ref<(string | undefined)[]>([]);

  /** Moves to the page after the current one, given the `nextCursor` of the current page. */
  function older(next: string): void {
    trail.value.push(cursor.value);
    cursor.value = next;
  }
  /** Moves back to the page before the current one. */
  function newer(): void {
    if (trail.value.length === 0) return;
    cursor.value = trail.value.pop();
  }
  function reset(): void {
    cursor.value = undefined;
    trail.value = [];
  }
  const hasNewer = computed(() => trail.value.length > 0);

  /** The position of the pager, to come back to it with `restore`. */
  function snapshot(): KeysetPosition {
    return { cursor: cursor.value, trail: [...trail.value] };
  }
  function restore(position: KeysetPosition): void {
    cursor.value = position.cursor;
    trail.value = [...position.trail];
  }

  return { cursor, hasNewer, older, newer, reset, snapshot, restore };
}
