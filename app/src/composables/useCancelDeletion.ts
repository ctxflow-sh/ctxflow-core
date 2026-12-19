import { nextTick, ref } from "vue";
import { toast } from "vue-sonner";
import { errorMessage, errorStatus } from "@/lib/errors";
import type { PurgeRestoreResultBody as RestoreResult } from "@/generated/api/types.gen";

/**
 * Cancel the deletion of a project, environment or organization in its grace period. A success says
 * so; a failure explains why (403, 409) and refreshes the list when the target is gone (404, 409).
 * Returns true when it was restored.
 */
export function useCancelDeletion(options: {
  /** Lower-case singular noun: `environment`. */
  noun: string;
  /** Who may cancel: `owners and admins`. */
  who: string;
  /** Reloads the list the target comes from; omit it when the caller reloads. */
  refresh?: () => Promise<unknown>;
  /** Id of the element of the live item (tabindex -1): it gets the focus once the list is back. */
  focusId?: (id: string) => string;
}) {
  /** Ids being restored: while any is, the cancel buttons are disabled. */
  const restoring = ref(new Set<string>());
  async function cancel(
    id: string,
    request: () => Promise<RestoreResult>,
  ): Promise<boolean> {
    restoring.value = new Set(restoring.value).add(id);
    try {
      let restored = false;
      let status: number | null = null;
      try {
        await request();
        restored = true;
        toast.success(`The ${options.noun} is back. Its data was not erased.`);
      } catch (e) {
        status = errorStatus(e);
        if (status === 409) {
          toast.error(
            "The grace period is over or the purge has started; this cannot be undone.",
          );
        } else if (status === 403) {
          toast.error(`Only ${options.who} can cancel a deletion.`);
        } else if (status === 404) {
          toast.error(`This ${options.noun} no longer exists.`);
        } else {
          toast.error(
            errorMessage(e, `Could not cancel the ${options.noun} deletion.`),
          );
        }
      }
      if (restored || status === 404 || status === 409) {
        try {
          await options.refresh?.();
        } catch {
          // The restore itself worked or the target is gone: a stale list is not a new error.
        }
      }
      if (restored && options.focusId) {
        await nextTick();
        document.getElementById(options.focusId(id))?.focus();
      }
      return restored;
    } finally {
      const next = new Set(restoring.value);
      next.delete(id);
      restoring.value = next;
    }
  }
  return { restoring, cancel };
}
