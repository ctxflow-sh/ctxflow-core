import { ref, type Ref } from "vue";
import { errorMessage } from "@/lib/errors";

/**
 * Submit of a form in a dialog: `save` sends it and answers what it did, the dialog closes and `saved`
 * gets that message; a failure stays in the dialog as `error`.
 */
export function useDialogSubmit(options: {
  open: Ref<boolean>;
  /** True while the form cannot be sent (incomplete, or already on its way). */
  blocked: () => boolean;
  save: () => Promise<string>;
  saved: (message: string) => void;
  /** Shown when the failure says nothing itself. */
  fallback: string;
  /** The message of a failure; by default the server's own. */
  explain?: (error: unknown, fallback: string) => string;
}) {
  const error = ref("");
  async function submit(): Promise<void> {
    if (options.blocked()) return;
    error.value = "";
    try {
      const message = await options.save();
      options.open.value = false;
      options.saved(message);
    } catch (e) {
      error.value = (options.explain ?? errorMessage)(e, options.fallback);
    }
  }
  return { error, submit };
}
