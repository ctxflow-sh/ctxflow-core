import { useEventListener, useIntervalFn } from "@vueuse/core";
import { ref } from "vue";
import { isNotHeld } from "@/lib/queues";

/** How long the server keeps a turn for a person. */
const HELD_MS = 10 * 60_000;
/** While the person works, the reservation is renewed when it is older than this. */
const RENEW_AFTER_MS = 2 * 60_000;
const CHECK_MS = 15_000;

/**
 * The reservation of the turn a person is on: renewed while they type or point, and `lost` when it ran out or
 * the server says it is not theirs.
 */
export function useReservation(renew: (itemId: string) => Promise<unknown>) {
  const lost = ref(false);
  let itemId: string | null = null;
  let renewedAt = 0;
  let workedAt = 0;

  async function extend(): Promise<void> {
    const id = itemId;
    if (id === null) return;
    const at = Date.now();
    try {
      await renew(id);
      if (itemId !== id) return;
      renewedAt = at;
      lost.value = false;
    } catch (e) {
      // Anything else (no network) is tried again at the next check.
      if (itemId === id && isNotHeld(e)) lost.value = true;
    }
  }

  /** Follows the reservation of an item just taken: it starts its ten minutes again. */
  async function hold(id: string): Promise<void> {
    itemId = id;
    lost.value = false;
    renewedAt = Date.now();
    workedAt = 0;
    await extend();
  }
  function forget(): void {
    itemId = null;
    lost.value = false;
  }

  function check(): void {
    if (itemId === null || lost.value) return;
    const now = Date.now();
    if (now - renewedAt >= HELD_MS) lost.value = true;
    else if (workedAt > renewedAt && now - renewedAt >= RENEW_AFTER_MS)
      void extend();
  }
  const worked = (): void => {
    // Reading is work too, but only on a page that is on screen.
    if (document.visibilityState !== "visible") return;
    workedAt = Date.now();
    check();
  };
  // Captured: the scroll of a column does not bubble.
  for (const event of [
    "keydown",
    "pointerdown",
    "pointermove",
    "input",
    "wheel",
    "scroll",
    "focus",
  ])
    useEventListener(window, event, worked, { passive: true, capture: true });
  useEventListener(document, "visibilitychange", check);
  useIntervalFn(check, CHECK_MS);

  return { lost, hold, forget };
}
