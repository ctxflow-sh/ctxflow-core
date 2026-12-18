import { computed, onScopeDispose, ref, watch } from "vue";
import { toast } from "vue-sonner";
import { errorMessage, errorStatus } from "@/lib/errors";
import type {
  PurgeDeleteImpactBody as DeleteImpact,
  PurgeNowResultBody as PurgeNowResult,
} from "@/generated/api/types.gen";

/** Milliseconds between two reads of the pending list while something is being purged. */
const POLL_MS = 1500;

/**
 * "Delete now" of a project, environment or organization that is pending deletion. `ask` opens the
 * typed-name confirmation, `confirm` sends the request and closes it, and from then on the item
 * shows as purging: the list is read every moment until the item is gone, then a toast says so and
 * `onGone` runs. An item the server lists as `purging` (after a reload) is followed the same way.
 * A failure explains why (403, 404, 409) and refreshes the list. When the confirmation opens it
 * reads what the purge takes (`readImpact`); if that fails the confirmation still works.
 */
export function usePurgeNow(options: {
  /** Lower-case singular noun: `environment`. */
  noun: string;
  /** Who may delete now: `owners and admins`. */
  who: string;
  /** Counts what the purge of an item takes with it. */
  readImpact: (id: string) => Promise<DeleteImpact>;
  /** The pending items as the page lists them. */
  items: () => { id: string; purging: boolean }[];
  /** Reloads that list. */
  refresh: () => Promise<unknown>;
  /** Runs once an item that was being purged is gone from the list. */
  onGone?: (id: string) => unknown;
}) {
  /** The item the confirmation is open for. */
  const target = ref<{ id: string; name: string } | null>(null);
  const open = computed({
    get: () => target.value !== null,
    set: (isOpen) => {
      if (!isOpen && !submitting.value) target.value = null;
    },
  });
  const submitting = ref(false);
  /** What the purge of the item of the confirmation takes; null until read or when it could not be. */
  const impact = ref<DeleteImpact | null>(null);
  const impactState = ref<"loading" | "ready" | "error">("loading");
  watch(target, async (item) => {
    impact.value = null;
    if (item === null) return;
    impactState.value = "loading";
    try {
      const parsed = await options.readImpact(item.id);
      if (target.value?.id !== item.id) return;
      impact.value = parsed;
      impactState.value = "ready";
    } catch {
      if (target.value?.id === item.id) impactState.value = "error";
    }
  });
  /** Ids followed until they leave the list: confirmed here, or listed as purging. */
  const following = ref(new Set<string>());
  /** Ids shown as purging: the ones followed and the ones the list flags. */
  const purging = computed(
    () =>
      new Set([
        ...following.value,
        ...options
          .items()
          .filter((i) => i.purging)
          .map((i) => i.id),
      ]),
  );
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;

  function follow(id: string): void {
    following.value = new Set(following.value).add(id);
    schedule();
  }

  async function tick(): Promise<void> {
    timer = undefined;
    try {
      await options.refresh();
    } catch {
      // A failed read is retried at the next tick.
    }
    const listed = options.items();
    for (const item of listed) if (item.purging) follow(item.id);
    for (const id of [...following.value]) {
      if (listed.some((i) => i.id === id)) continue;
      const next = new Set(following.value);
      next.delete(id);
      following.value = next;
      toast.success(`The ${options.noun} was deleted for good.`);
      await options.onGone?.(id);
    }
    schedule();
  }

  function schedule(): void {
    if (timer !== undefined || stopped || following.value.size === 0) return;
    timer = setTimeout(() => void tick(), POLL_MS);
  }

  // After a reload the server flags what is being purged: follow it too.
  watch(
    () => options.items(),
    (items) => {
      for (const item of items)
        if (item.purging && !following.value.has(item.id)) follow(item.id);
    },
    { immediate: true },
  );
  onScopeDispose(() => {
    stopped = true;
    clearTimeout(timer);
  });

  /** Opens the confirmation for an item. */
  function ask(item: { id: string; name: string }): void {
    target.value = item;
  }

  /** Sends the request for the item of the confirmation. */
  async function confirm(
    request: (id: string) => Promise<PurgeNowResult>,
  ): Promise<void> {
    const current = target.value;
    if (current === null || submitting.value) return;
    submitting.value = true;
    try {
      await request(current.id);
      submitting.value = false;
      target.value = null;
      follow(current.id);
    } catch (e) {
      const status = errorStatus(e);
      if (status === 403) {
        toast.error(`Only ${options.who} can delete a ${options.noun} now.`);
      } else if (status === 404) {
        toast.error(`This ${options.noun} no longer exists.`);
      } else {
        toast.error(
          errorMessage(e, `Could not delete the ${options.noun} now.`),
        );
      }
      submitting.value = false;
      target.value = null;
      if (status === 404 || status === 409) {
        try {
          await options.refresh();
        } catch {
          // A stale list is not a new error.
        }
      }
    }
  }

  return {
    target,
    open,
    submitting,
    impact,
    impactState,
    purging,
    ask,
    confirm,
  };
}
