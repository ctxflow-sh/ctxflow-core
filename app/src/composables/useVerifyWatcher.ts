import { useQueryClient } from "@tanstack/vue-query";
import { computed, onScopeDispose, reactive, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { toast } from "vue-sonner";
import LedgerVerifyToast from "@/components/ledger/LedgerVerifyToast.vue";
import { useOrgRole } from "@/composables/useOrgRole";
import {
  VERIFY_LIST_LIMIT,
  VERIFY_POLL_MS,
  VERIFY_TOAST_OK_MS,
  isEnded,
  lastVerification,
} from "@/lib/ledger-verify";
import { environmentPath } from "@/lib/nav";
import { listLedgerVerificationsOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type { LedgerVerificationBody } from "@/generated/api/types.gen";

/** A verification that is followed until it ends. */
interface Followed {
  projectId: string;
  environmentId: string;
}

/** The verifications followed, by environment (one run is active per environment). */
const followed = reactive(new Map<string, Followed>());
/** Environments whose last read failed: the status row says it retries. */
const failing = reactive(new Set<string>());
/** A "View event" asked while the ledger page of that environment is already on screen. */
export const viewEventRequest = ref<{
  environmentId: string;
  seq: number;
  n: number;
} | null>(null);

/** The query of the latest verifications of an environment (the page and the watcher share it). */
export function verificationsQuery(environmentId: string) {
  return listLedgerVerificationsOptions({
    path: { environmentId },
    query: { limit: VERIFY_LIST_LIMIT },
  });
}

/** Follows the active verification of an environment: it is read every moment until it ends. */
export function followVerification(entry: Followed): void {
  followed.set(entry.environmentId, entry);
}

/** Whether the last read of the verifications of an environment failed. */
export function isRetrying(environmentId: string): boolean {
  return failing.has(environmentId);
}

/**
 * Mounted once, in the app layout: reads the verification of every followed environment every 1.5 s until it ends,
 * and tells owners and admins how it ended with a toast, on whichever page they are. A read that fails keeps the
 * last state and is tried again.
 */
export function useVerifyWatcher(): void {
  const queryClient = useQueryClient();
  const router = useRouter();
  const route = useRoute();
  const { can } = useOrgRole();
  const mayAct = computed(() => can({ environment: ["update"] }));
  let timer: ReturnType<typeof setTimeout> | undefined;
  let stopped = false;
  let requests = 0;

  function viewEvent(entry: Followed, seq: number): void {
    const path = environmentPath(
      entry.projectId,
      entry.environmentId,
      "ledger",
    );
    if (route.path === path) {
      viewEventRequest.value = {
        environmentId: entry.environmentId,
        seq,
        n: ++requests,
      };
    } else void router.push({ path, query: { seq: String(seq) } });
  }

  /** Tells how a run ended: a success goes away by itself, a failure stays until it is closed. */
  function tell(entry: Followed, run: LedgerVerificationBody): void {
    const last = lastVerification([run]);
    if (last.kind === "none") return;
    const id = `ledger-verify-${run.id}`;
    toast.custom(LedgerVerifyToast, {
      id,
      duration: last.kind === "intact" ? VERIFY_TOAST_OK_MS : Infinity,
      componentProps: {
        last,
        onView: (seq: number) => {
          toast.dismiss(id);
          viewEvent(entry, seq);
        },
      },
    });
  }

  /** The latest verifications of the environment of the entry, read from the server (never from the cache). */
  function latest(entry: Followed) {
    return queryClient.query({
      ...verificationsQuery(entry.environmentId),
      staleTime: 0,
    });
  }

  async function read(entry: Followed): Promise<void> {
    try {
      const data = await latest(entry);
      failing.delete(entry.environmentId);
      const newest = data.verifications[0];
      if (newest === undefined || isEnded(newest)) {
        followed.delete(entry.environmentId);
        // Who may act is known by now, even when the role loaded after the run began.
        if (newest !== undefined && mayAct.value) tell(entry, newest);
      }
    } catch {
      failing.add(entry.environmentId);
    }
  }

  async function tick(): Promise<void> {
    timer = undefined;
    await Promise.all([...followed.values()].map(read));
    schedule();
  }

  function schedule(): void {
    if (timer !== undefined || stopped || followed.size === 0) return;
    timer = setTimeout(() => void tick(), VERIFY_POLL_MS);
  }

  /** A page loaded while a run is active: the environment on screen is read once and its active run is followed. */
  async function discover(entry: Followed): Promise<void> {
    try {
      const data = await latest(entry);
      const newest = data.verifications[0];
      if (newest !== undefined && !isEnded(newest)) followVerification(entry);
    } catch {
      // The ledger page shows its own error; a page without it has nothing to say about a read that failed.
    }
  }
  // On load and when the environment changes, for who is told how a run ended (the role may load after the page).
  watch(
    () => [route.params.id, route.params.environmentId, mayAct.value] as const,
    ([projectId, environmentId, may]) => {
      if (
        may &&
        typeof projectId === "string" &&
        typeof environmentId === "string"
      )
        void discover({ projectId, environmentId });
    },
    { immediate: true },
  );
  // Following also starts from the page (a run seen or started); the loop starts with the first entry.
  watch(() => followed.size, schedule, { immediate: true });
  onScopeDispose(() => {
    stopped = true;
    clearTimeout(timer);
  });
}
