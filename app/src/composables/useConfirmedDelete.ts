import { ref, type Ref } from "vue";
import { toast } from "vue-sonner";
import { cancelNotice, type DeleteScope } from "@/lib/account-data";
import { useActiveEnvironment } from "@/composables/useActiveEnvironment";
import { errorMessage } from "@/lib/errors";
import type { PurgeDeleteResultBody as DeleteResult } from "@/generated/api/types.gen";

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
  /** What is deleted; says who can cancel it. */
  scope: Exclude<DeleteScope, "account">;
  /** Where the delete can be cancelled from, after "cancel": `from the Projects list`. */
  cancelHint: string;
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
      const cancel = cancelNotice(options.scope, options.cancelHint);
      const ending = cancel === null ? "." : "; " + cancel + ".";
      toast.success(
        `${options.label} deleted. Its data is erased for good in ${result.graceDays} days${ending}`,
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
