import { toast } from "vue-sonner";
import { errorMessage } from "@/lib/errors";
import type { DeleteResult } from "#shared/purge";

/**
 * The delete of a project, environment or organization behind a `DangerZone`: sends the delete request,
 * closes the confirmation, forgets the active environment and says when the data is erased for
 * good. `then` runs last (leave the page, refresh); a failure shows its message.
 */
export function useConfirmedDelete<R extends DeleteResult>(options: {
  /** Sends the `DELETE` request. */
  request: () => Promise<R>;
  /** Capitalized singular noun: `Project`. */
  label: string;
  open: Ref<boolean>;
  then: (result: R) => Promise<void>;
}) {
  const deleting = ref(false);
  const noun = options.label.toLowerCase();
  async function remove(): Promise<void> {
    deleting.value = true;
    try {
      const result = await options.request();
      options.open.value = false;
      useActiveEnvironment().clear();
      toast.success(
        `${options.label} deleted. Its data is erased for good in ${result.graceDays} days.`,
      );
      await options.then(result);
    } catch (e) {
      toast.error(errorMessage(e, `Could not delete the ${noun}.`));
    } finally {
      deleting.value = false;
    }
  }
  return { deleting, remove };
}
