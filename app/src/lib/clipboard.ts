import { toast } from "vue-sonner";

/** Copies `text` to the clipboard and tells the user with a toast. */
export async function copyText(text: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
    toast.success("Copied to the clipboard.");
  } catch {
    toast.error("Could not copy. Select the text and copy it by hand.");
  }
}
