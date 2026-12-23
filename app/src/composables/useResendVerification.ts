import { ref } from "vue";
import { sendVerificationEmail } from "@/generated/api/sdk.gen";

/**
 * Sends a new email-confirmation link for the signed-in user. `state` is `sent` after a success and
 * `failed` after a refusal (the server answers 404 when mail is not configured, 429 when asked too often).
 */
export function useResendVerification() {
  const pending = ref(false);
  const state = ref<"idle" | "sent" | "failed">("idle");

  async function resend(): Promise<void> {
    if (pending.value) return;
    pending.value = true;
    try {
      const { error } = await sendVerificationEmail();
      state.value = error === undefined ? "sent" : "failed";
    } catch {
      state.value = "failed";
    } finally {
      pending.value = false;
    }
  }

  return { pending, state, resend };
}
