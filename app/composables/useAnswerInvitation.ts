import { toast } from "vue-sonner";
import { errorMessage } from "@/lib/errors";

export type InvitationAnswer = "accepted" | "declined" | "failed";

/**
 * Accepts or declines an organization invitation. Accepting reloads the session and the shell
 * data, opens `/projects` and says `You joined <organization>.`; declining only reports it, so the
 * caller decides where to go. The reload skips the invitation's own `invitation-<id>` data: the server
 * no longer returns an accepted invitation.
 * `busy` holds the id being answered (null when idle); a failure toasts and returns "failed".
 */
export function useAnswerInvitation() {
  const busy = ref<string | null>(null);
  const nuxtApp = useNuxtApp();

  async function answer(
    invitationId: string,
    accept: boolean,
    organizationName: string,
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
      const own = `invitation-${invitationId}`;
      await refreshNuxtData(
        Object.keys(nuxtApp.payload.data).filter((key) => key !== own),
      );
      await navigateTo("/projects");
      toast.success(`You joined ${organizationName}.`);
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
