import { useQuery, useQueryClient } from "@tanstack/vue-query";
import {
  computed,
  inject,
  onScopeDispose,
  provide,
  reactive,
  ref,
  watch,
  type InjectionKey,
} from "vue";
import { toast } from "vue-sonner";
import { useClientNow } from "@/composables/useClientNow";
import { useOrgRole } from "@/composables/useOrgRole";
import {
  followVerification,
  isRetrying,
  releaseVerification,
  verificationsQuery,
} from "@/composables/useVerifyWatcher";
import { errorMessage, errorStatus } from "@/lib/errors";
import {
  PACE_SAMPLES,
  activeRun,
  activityOf,
  brokenSeqOf,
  lastVerification,
  limitReached,
  phaseProgress,
  timeLeftText,
  type PaceSample,
} from "@/lib/ledger-verify";
import { startLedgerVerification } from "@/generated/api/sdk.gen";

/** What the ledger page provides to the parts of the verification (the button, the status row). */
export type LedgerVerify = ReturnType<typeof readLedgerVerify>;
const VERIFY_KEY: InjectionKey<LedgerVerify> = Symbol("ledger-verify");

/** The verification the ledger page provides. */
export function injectLedgerVerify(): LedgerVerify {
  const verify = inject(VERIFY_KEY);
  if (verify === undefined)
    throw new Error("The verification is provided by the ledger page");
  return verify;
}

/**
 * The verification of the chain of an environment, for the ledger page: the latest runs, the run in progress
 * (read every 1.5 s by the app layout until it ends), the daily limit, and the start. Owners and admins start it;
 * every role sees it run and the last result. The parts of the page get it with `injectLedgerVerify`.
 */
export function useLedgerVerify(ids: {
  projectId: string;
  environmentId: string;
}): LedgerVerify {
  const verify = readLedgerVerify(ids);
  provide(VERIFY_KEY, verify);
  return verify;
}

function readLedgerVerify(ids: { projectId: string; environmentId: string }) {
  const queryClient = useQueryClient();
  const { can } = useOrgRole();
  const canStart = computed(() => can({ environment: ["update"] }));
  const now = useClientNow(10_000);

  const list = useQuery({
    ...verificationsQuery(ids.environmentId),
    retry: false,
  });
  const runs = computed(() => list.data.value?.verifications ?? []);
  const run = computed(() => activeRun(runs.value));
  const activity = computed(() => activityOf(run.value));
  const last = computed(() => lastVerification(runs.value));
  /** Where the last verification found the chain broken (for the marks of the timeline), else null. */
  const brokenSeq = computed(() => brokenSeqOf(last.value));
  const progress = computed(() =>
    run.value === undefined ? null : phaseProgress(run.value),
  );

  // The limit, as the server counts it; a refused start (429) holds it until the units are renewed.
  const refusedUntil = ref<number | null>(null);
  const limit = computed(() => list.data.value?.limit ?? null);
  const limited = computed(() => {
    if (limit.value === null) return false;
    const holds =
      refusedUntil.value !== null && (now.value ?? 0) < refusedUntil.value;
    return holds || limitReached(limit.value);
  });

  // Follow the run in progress: it is read by the layout until it ends, and its end is told to who may act.
  watch(
    () => run.value?.id,
    (id) => {
      if (id !== undefined)
        followVerification({ ...ids, notify: canStart.value });
    },
    { immediate: true },
  );
  onScopeDispose(() => releaseVerification(ids.environmentId));

  // The pace of the phase that counts events, from the last reads.
  const samples = ref<PaceSample[]>([]);
  watch(
    () => [run.value?.id, run.value?.phase, run.value?.done] as const,
    ([id, phase, done], before) => {
      if (id === undefined || phase !== "chain" || done === undefined) {
        samples.value = [];
        return;
      }
      const kept = id === before?.[0] ? samples.value : [];
      samples.value = [...kept, { at: Date.now(), done }].slice(-PACE_SAMPLES);
    },
    { immediate: true },
  );
  /** "about 9 min left", "measuring the pace", or null where no time is shown. */
  const timeLeft = computed<string | null>(() => {
    const r = run.value;
    const p = progress.value;
    if (
      r === undefined ||
      p === null ||
      !p.counts ||
      activity.value !== "running"
    )
      return null;
    return timeLeftText(samples.value, p.done, p.total) ?? "measuring the pace";
  });

  /** Moves the focus to the status row (it is told when a run starts). */
  const focusRequest = ref(0);
  const starting = ref(false);

  /** Starts a verification; one that is already running is shown instead. */
  async function start(): Promise<void> {
    if (starting.value || !canStart.value) return;
    starting.value = true;
    try {
      const { data } = await startLedgerVerification({
        path: { environmentId: ids.environmentId },
        throwOnError: true,
      });
      // The run shows at once, queued; the list read that follows brings the usage of the limit.
      queryClient.setQueryData(
        verificationsQuery(ids.environmentId).queryKey,
        (old) =>
          old === undefined
            ? undefined
            : {
                ...old,
                verifications: [
                  data,
                  ...old.verifications.filter((v) => v.id !== data.id),
                ],
              },
      );
      // Followed from here too: the page may be left before the read of the list brings the run.
      followVerification({ ...ids, notify: canStart.value });
      focusRequest.value += 1;
    } catch (e) {
      if (errorStatus(e) === 429) {
        refusedUntil.value =
          limit.value === null ? null : Date.parse(limit.value.resetsAt);
      } else {
        toast.error(errorMessage(e, "Could not start the verification."));
      }
    } finally {
      starting.value = false;
      await queryClient.invalidateQueries({
        queryKey: verificationsQuery(ids.environmentId).queryKey,
      });
    }
  }

  const state = reactive({
    list,
    run,
    activity,
    last,
    brokenSeq,
    progress,
    timeLeft,
    limit,
    limited,
    canStart,
    starting,
    focusRequest,
    now,
    retrying: computed(() => isRetrying(ids.environmentId)),
    start,
  });
  return state;
}
