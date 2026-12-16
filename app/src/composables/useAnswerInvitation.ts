import { ref } from "vue";
import { useRouter } from "vue-router";
import { toast } from "vue-sonner";
import { useAuthClient } from "@/composables/useAuthClient";
import {
  keepQueries,
  useOrganizationChange,
} from "@/composables/useOrganizationChange";
import { errorMessage } from "@/lib/errors";

export type InvitationAnswer = "accepted" | "declined" | "failed";

/**
 * Accepts or declines an organization invitation. Accepting resets the cached data of the previous
 * organization, opens `/projects` and says `You joined <organization>.`; declining only reports it,
 * so the caller decides where to go.
 * `busy` holds the id being answered (null when idle); a failure toasts (unless `quiet`) and returns "failed".
 */
export function useAnswerInvitation() {
  const busy = ref<string | null>(null);
  const router = useRouter();
  const afterOrganizationChange = useOrganizationChange();

  async function answer(
    invitationId: string,
    accept: boolean,
    organizationName: string,
    options: { quiet?: boolean } = {},
  ): Promise<InvitationAnswer> {
    const fail = (message: string): void => {
      if (options.quiet !== true) toast.error(message);
    };
    busy.value = invitationId;
    try {
      const client = useAuthClient().organization;
      const { error } = accept
        ? await client.acceptInvitation({ invitationId })
        : await client.rejectInvitation({ invitationId });
      if (error) {
        fail(errorMessage(error, "Could not answer the invitation."));
        return "failed";
      }
      if (!accept) return "declined";
      // The invitation page still shows this invitation until the navigation.
      await afterOrganizationChange(keepQueries(["invitation", invitationId]));
      await router.push("/projects");
      toast.success(`You joined ${organizationName}.`);
      return "accepted";
    } catch (e) {
      fail(errorMessage(e, "Could not answer the invitation."));
      return "failed";
    } finally {
      busy.value = null;
    }
  }

  return { busy, answer };
}
