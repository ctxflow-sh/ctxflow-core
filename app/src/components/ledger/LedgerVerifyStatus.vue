<script setup lang="ts">
/**
 * The verification of the chain, as the ledger page shows it to every role: a run in progress (queued, running or
 * paused, with the step, the progress of the step and the time left), or the last result. The run is read by the
 * app layout; this only shows it.
 */
import { CircleAlert, CircleCheck, Pause, ShieldCheck } from "@lucide/vue";
import { computed, nextTick, ref, watch } from "vue";
import { Button } from "@/components/ui/button";
import ViewError from "@/components/views/ViewError.vue";
import { injectLedgerVerify } from "@/composables/useLedgerVerify";
import {
  agoText,
  limitText,
  stepLine,
  type VerifyActivity,
} from "@/lib/ledger-verify";

const emit = defineEmits<{
  /** The user wants to see the event where the chain fails. */
  viewEvent: [seq: number];
}>();

const verify = injectLedgerVerify();
const root = ref<HTMLElement | null>(null);

// The focus goes to the row when a run starts (a screen reader reads where the progress is).
watch(
  () => verify.focusRequest,
  async () => {
    await nextTick();
    root.value?.focus();
  },
);

const run = computed(() => verify.run);
const activity = computed<VerifyActivity | "idle">(
  () => verify.activity ?? "idle",
);
const paused = computed(() => activity.value === "paused");
const queued = computed(() => activity.value === "queued");
const progress = computed(() => verify.progress);
const line = computed(() =>
  run.value === undefined || progress.value === null
    ? ""
    : stepLine(run.value, progress.value, verify.timeLeft),
);
const percent = computed(() => progress.value?.percent ?? 0);
/** No total to measure against: the bar only moves, and the count is the event count. */
const indeterminate = computed(
  () =>
    queued.value ||
    (progress.value?.counts === true && progress.value.total === null),
);
const ariaText = computed(() =>
  queued.value ? "Queued" : `${line.value}, ${percent.value} % of this step`,
);
const since = computed(() => {
  const r = run.value;
  if (r === undefined || verify.now === null) return "";
  return agoText(verify.now - Date.parse(r.startedAt ?? r.requestedAt));
});
const message = computed(() => {
  if (queued.value)
    return "Queued. It starts in a moment. It continues if you leave this page.";
  if (paused.value)
    return `Started ${since.value}. The server sleeps while nobody is active; the progress is kept.`;
  return `Started ${since.value}. It continues if you leave this page.`;
});

const last = computed(() => verify.last);
const lastAgo = computed(() => {
  const l = last.value;
  if (l.kind === "none" || verify.now === null) return "";
  return agoText(verify.now - Date.parse(l.at));
});
const idleTone = computed(() => {
  const kind = last.value.kind;
  if (kind === "intact") return "border-success/40 bg-success/5";
  if (kind === "broken" || kind === "unfinished")
    return "border-destructive/50 bg-destructive/5";
  return "border-border";
});
const limitLine = computed(() =>
  verify.limit === null || verify.now === null
    ? ""
    : limitText(verify.limit, verify.now),
);

// What a screen reader is told when the state of the run changes.
const announcement = ref("");
watch(
  activity,
  (now, before) => {
    if (now === "queued") announcement.value = "Verify chain: queued.";
    else if (now === "paused")
      announcement.value =
        "Verify chain paused. It continues when there is activity.";
    else if (now === "running")
      announcement.value =
        before === "paused"
          ? "Verifying the chain again."
          : "Verifying the chain.";
  },
  { flush: "post" },
);
</script>

<template>
  <ViewError
    v-if="verify.list.isError && verify.list.data === undefined"
    what="the verification status"
    @retry="verify.list.refetch()"
  />
  <section
    v-else-if="verify.list.data !== undefined"
    ref="root"
    tabindex="-1"
    aria-label="Verify chain status"
    :class="[
      'mx-4 mt-3 flex items-start gap-3 rounded-lg border px-3 py-2.5 text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring',
      run !== undefined
        ? paused
          ? 'border-warning/60 bg-warning/5'
          : 'border-border'
        : idleTone,
    ]"
    data-testid="ledger-verify-status"
    :data-phase="activity"
  >
    <template v-if="run !== undefined && progress !== null">
      <Pause
        v-if="paused"
        class="mt-0.5 size-4 shrink-0 text-warning"
        aria-hidden="true"
      />
      <ShieldCheck
        v-else
        class="mt-0.5 size-4 shrink-0 text-primary"
        aria-hidden="true"
      />
      <div class="min-w-0 flex-1 space-y-1.5">
        <div class="flex flex-wrap items-baseline gap-x-3 gap-y-0.5">
          <b class="font-semibold">{{
            paused ? "Paused: continues when there is activity" : "Verifying…"
          }}</b>
          <span
            v-if="!queued"
            class="text-xs text-muted-foreground tabular-nums"
            data-testid="ledger-verify-phase"
            >{{ line }}</span
          >
          <span
            v-if="verify.retrying"
            class="text-xs text-warning"
            data-testid="ledger-verify-retrying"
            >Could not read the progress, retrying…</span
          >
        </div>
        <div class="flex items-center gap-3">
          <div
            class="relative h-1.5 flex-1 overflow-hidden rounded-full bg-muted"
            role="progressbar"
            aria-label="Verify chain progress of the current step"
            aria-valuemin="0"
            :aria-valuemax="progress.total ?? undefined"
            :aria-valuenow="indeterminate ? undefined : progress.done"
            :aria-valuetext="ariaText"
            data-testid="ledger-verify-progress"
            :data-done="progress.done"
            :data-total="progress.total ?? ''"
            :data-phase-index="run.phaseIndex"
            :data-phase-count="run.phaseCount"
          >
            <div
              v-if="indeterminate"
              :class="[
                'loading-bar-run h-full w-1/3 rounded-full motion-reduce:w-full motion-reduce:animate-none motion-reduce:opacity-45',
                paused ? 'bg-warning' : 'bg-primary',
              ]"
            />
            <div
              v-else
              :class="[
                'h-full rounded-full transition-[width] motion-reduce:transition-none',
                paused ? 'bg-warning' : 'bg-primary',
              ]"
              :style="{ width: `${percent}%` }"
            />
          </div>
          <span
            v-if="!indeterminate"
            class="w-10 text-right text-xs text-muted-foreground tabular-nums"
            data-testid="ledger-verify-percent"
            >{{ percent }} %</span
          >
        </div>
        <p class="text-xs text-muted-foreground">
          <span data-testid="ledger-verify-message">{{ message }}</span>
          <span
            v-if="run.note !== null && !queued"
            class="ml-2 border-l border-border pl-2 tabular-nums"
            data-testid="ledger-verify-note"
            >Last checked event #{{ run.note.lastSeq }}</span
          >
        </p>
      </div>
    </template>
    <template v-else>
      <CircleAlert
        v-if="last.kind === 'broken' || last.kind === 'unfinished'"
        class="mt-0.5 size-4 shrink-0 text-destructive"
        aria-hidden="true"
      />
      <CircleCheck
        v-else
        :class="[
          'mt-0.5 size-4 shrink-0',
          last.kind === 'intact' ? 'text-success' : 'text-muted-foreground',
        ]"
        aria-hidden="true"
      />
      <div class="min-w-0 flex-1 space-y-1">
        <p
          data-testid="ledger-verify-last"
          :data-result="
            last.kind === 'intact'
              ? 'ok'
              : last.kind === 'none'
                ? 'none'
                : 'failed'
          "
        >
          <template v-if="last.kind === 'none'">No verification yet</template>
          <template v-else-if="last.kind === 'intact'"
            >Last verification: {{ lastAgo }}, intact up to #{{
              last.upTo
            }}</template
          >
          <template v-else-if="last.kind === 'broken'"
            >Last verification: {{ lastAgo }}, failed at event #{{ last.seq }}:
            {{ last.reason }}</template
          >
          <template v-else
            >The verification did not finish: {{ last.reason }}</template
          >
          <span
            v-if="verify.retrying"
            class="ml-2 text-xs text-warning"
            data-testid="ledger-verify-retrying"
            >Could not read the status, retrying…</span
          >
        </p>
        <p
          v-if="last.kind === 'intact' && last.fromSeq !== null"
          class="text-xs text-muted-foreground"
        >
          Verified from event #{{ last.fromSeq }}: the retention removed the
          earlier events while it ran.
        </p>
        <p
          v-if="verify.canStart && verify.limited"
          id="ledger-verify-limit"
          class="text-xs text-warning"
          data-testid="ledger-verify-limit"
        >
          {{ limitLine }}
        </p>
      </div>
      <Button
        v-if="last.kind === 'broken'"
        variant="outline"
        size="xs"
        data-testid="ledger-verify-view-event"
        @click="emit('viewEvent', last.seq)"
        >View event</Button
      >
      <Button
        v-if="last.kind === 'unfinished' && verify.canStart && !verify.limited"
        variant="outline"
        size="xs"
        :disabled="verify.starting"
        data-testid="ledger-verify-retry"
        @click="verify.start()"
        >Try again</Button
      >
    </template>
    <p class="sr-only" aria-live="polite" data-testid="ledger-verify-live">
      {{ announcement }}
    </p>
  </section>
</template>
