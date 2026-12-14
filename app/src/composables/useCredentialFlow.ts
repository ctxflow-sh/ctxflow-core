import { ref, type Ref } from "vue";
import { toast } from "vue-sonner";
import { errorMessage } from "@/lib/errors";

/** The credential a revoke confirmation is about. */
interface RevokeTarget {
  id: string;
  name: string;
}

/** What `useCredentialFlow` gives: the state of the three dialogs and the two requests. */
interface CredentialFlow {
  createOpen: Ref<boolean>;
  pending: Ref<boolean>;
  secret: Ref<string | null>;
  revokeTarget: Ref<RevokeTarget | null>;
  create: (request: () => Promise<{ secret: string }>) => Promise<boolean>;
  revoke: (
    request: (target: RevokeTarget) => Promise<unknown>,
  ) => Promise<void>;
}

/**
 * State and requests of the flow create -> secret shown once -> revoke of one kind of credential
 * (see `CredentialDialogs`). The caller sends the requests; this keeps the dialogs' state, one
 * `pending` flag for both, the toasts of a failed request and the reload after a success. `noun`
 * names the credential in those toasts ("API key", "service key").
 */
export function useCredentialFlow(
  noun: string,
  reload: () => Promise<void>,
): CredentialFlow {
  const createOpen = ref(false);
  const pending = ref(false);
  /** Full secret just created. Lives only in this ref; never persisted. */
  const secret = ref<string | null>(null);
  const revokeTarget = ref<RevokeTarget | null>(null);

  /** Runs `request`; on success shows its secret once, closes the form and reloads. Returns whether it worked. */
  async function create(
    request: () => Promise<{ secret: string }>,
  ): Promise<boolean> {
    if (pending.value) return false;
    pending.value = true;
    try {
      secret.value = (await request()).secret;
      createOpen.value = false;
      await reload();
      return true;
    } catch (e) {
      toast.error(errorMessage(e, `Could not create the ${noun}.`));
      return false;
    } finally {
      pending.value = false;
    }
  }

  /** Runs `request` for the credential picked to revoke; on success closes the confirmation and reloads. */
  async function revoke(
    request: (target: RevokeTarget) => Promise<unknown>,
  ): Promise<void> {
    const target = revokeTarget.value;
    if (target === null || pending.value) return;
    pending.value = true;
    try {
      await request(target);
      revokeTarget.value = null;
      await reload();
    } catch (e) {
      toast.error(errorMessage(e, `Could not revoke the ${noun}.`));
    } finally {
      pending.value = false;
    }
  }

  return { createOpen, pending, secret, revokeTarget, create, revoke };
}
