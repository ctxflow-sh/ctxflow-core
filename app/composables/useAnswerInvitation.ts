import { toast } from "vue-sonner";
import { errorMessage } from "@/lib/errors";

export type InvitationAnswer = "accepted" | "declined" | "failed";

/**
 * Accepts or declines an organization invitation. Accepting reloads the session and the shell
 * data and opens `/projects`; declining only reports it, so the caller decides where to go.
 * `busy` holds the id being answered (null when idle); a failure toasts and returns "failed".
 */
export function useAnswerInvitation() {
  const busy = ref<string | null>(null);

  async function answer(
    invitationId: string,
    accept: boolean,
  ): Promise<InvitationAnswer> {
    busy.value = invitationId;
    try {
      const client = useAuthClient().organization;
      const { error } = accept
        ? await client.acceptInvitation({ invitationId })
        : await client.rejectInvitation({ invitationId });
      if (error) {
        toast.error(errorMessage(error, "Could not answer the invitation."));
        return "failed";
      }
      if (!accept) return "declined";
      await loadSession();
      await refreshNuxtData();
      await navigateTo("/projects");
      return "accepted";
    } catch (e) {
      toast.error(errorMessage(e, "Could not answer the invitation."));
      return "failed";
    } finally {
      busy.value = null;
    }
  }

  return { busy, answer };
}
