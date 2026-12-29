import { toast } from "vue-sonner";

/** Copies `text` to the clipboard and tells the user with a toast: `done`, or `failed` when the browser refuses. */
export async function copyText(
  text: string,
  {
    done = "Copied to the clipboard.",
    failed = "Could not copy. Select the text and copy it by hand.",
  } = {},
): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
    toast.success(done);
  } catch {
    toast.error(failed);
  }
}
