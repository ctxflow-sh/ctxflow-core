<script setup lang="ts">
/**
 * Mockup (UX pass, phase 3, M8 + M5): the proposed shell, shown on the Data received page (was
 * Signals). Sidebar per the new IA with one active item, project and environment switcher with
 * status glyphs, context bar with the ingest status line and the range, sheet navigation under
 * 768 px. `?state=` picks the ingest scenario: receiving, silent, rejected, stopped. Data received
 * names no S-codes: the code sits in the (i) of each row.
 */
import AlertLine from "@/components/design/ux/AlertLine.vue";
import MockupBar from "@/components/design/ux/MockupBar.vue";
import UxShell from "@/components/design/ux/UxShell.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import type { SignalCapability, SignalId } from "#shared/capabilities";
import { TONE_TEXT, type StateTone } from "@/design/ux-p1";
import {
  SHELL,
  SHELL_SCENARIOS,
  withStatus,
  type ShellScenario,
} from "@/design/ux-p3";
import { formatDateTime, formatDay } from "@/lib/format";

definePageMeta({ layout: false });
useHead({ title: "Data received · UX phase 3 · ctxflow" });

const param = useQueryParam();
const state = computed<ShellScenario>(
  () => SHELL_SCENARIOS.find((s) => s === param("state")) ?? "receiving",
);
const sc = computed(() => SHELL[state.value]);
const environments = computed(() => withStatus(sc.value.status));

const STATES = computed(() =>
  SHELL_SCENARIOS.map((s) => ({
    label: s,
    to: { query: { state: s } },
    current: s === state.value,
  })),
);

const AGENT: readonly SignalId[] = ["S1", "S2", "S3", "S4", "S5", "S6", "S7"];
const OBSERVERS: readonly SignalId[] = ["S9", "S10"];

const groups = computed(() => [
  {
    label: "From the agent",
    rows: sc.value.caps.signals.filter((s) => AGENT.includes(s.signal)),
  },
  {
    label: "From the observers",
    rows: sc.value.caps.signals.filter((s) => OBSERVERS.includes(s.signal)),
  },
]);
const notCollected = computed(() =>
  sc.value.caps.signals.filter((s) => s.state === "not_collected"),
);

/** The one state word of a row and its tone. */
function stateOf(s: SignalCapability): { text: string; tone: StateTone } {
  switch (s.state) {
    case "active":
      return { text: "receiving", tone: "ok" };
    case "stopped":
      return {
        text: `stopped ${s.stoppedDaysAgo ?? "?"} d`,
        tone: "attention",
      };
    case "never_seen":
      return { text: "never received", tone: "neutral" };
    case "not_collected":
      return { text: "not collected", tone: "neutral" };
  }
  return { text: "", tone: "neutral" };
}
const DOT: Record<StateTone, string> = {
  ok: "bg-success",
  attention: "border-2 border-warning",
  failed: "bg-destructive",
  neutral: "border-2 border-muted-foreground/60",
};
const stopped = computed(() => sc.value.status.stopped[0] ?? null);
</script>

<template>
  <div
    class="[--muted-foreground:#4b545d] dark:[--muted-foreground:#b4bac3]"
    data-proposed-token="muted-foreground"
  >
    <UxShell active="data-received" :environments="environments">
      <template #mockup>
        <MockupBar :states="STATES" :phase="3" />
      </template>

      <div :key="state" class="mx-auto flex max-w-4xl flex-col gap-4 sm:gap-5">
        <h1
          class="text-2xl font-semibold tracking-[-0.02em]"
          data-testid="view-title"
        >
          Data received
        </h1>

        <AlertLine
          v-if="sc.status.state === 'rejected' && sc.status.rejection"
          tone="failed"
          :action="{ label: 'Keys', to: '/design/ux-keys?state=rejected' }"
        >
          Data rejected: key
          <strong class="font-medium">{{ sc.status.rejection.keyName }}</strong>
          is revoked and still in use.
        </AlertLine>
        <AlertLine
          v-else-if="sc.status.state === 'silent' && sc.status.lastEventAt"
          tone="attention"
        >
          No data since {{ formatDateTime(sc.status.lastEventAt) }}.
        </AlertLine>
        <AlertLine v-else-if="stopped" tone="attention">
          {{ stopped.name }} stopped {{ stopped.daysAgo }} days ago; turns keep
          arriving.
        </AlertLine>

        <section
          v-for="g in groups"
          :key="g.label"
          class="rounded-lg border border-border bg-card"
          :data-testid="`received-${g.label === 'From the agent' ? 'agent' : 'observers'}`"
        >
          <h2 class="px-4 pt-3 pb-1 text-xs text-muted-foreground sm:px-5">
            {{ g.label }}
          </h2>
          <ul>
            <li
              v-for="s in g.rows"
              :key="s.signal"
              class="grid grid-cols-[0.75rem_minmax(0,1fr)_auto_1.25rem] items-center gap-3 px-4 py-2.5 text-sm sm:grid-cols-[0.75rem_minmax(0,1fr)_8rem_7rem_1.25rem] sm:px-5"
              :data-testid="`received-row-${s.signal}`"
              :data-state="s.state"
            >
              <span
                :class="['size-2 rounded-full', DOT[stateOf(s).tone]]"
                aria-hidden="true"
              />
              <span class="truncate">{{ s.name }}</span>
              <span :class="['tabular-nums', TONE_TEXT[stateOf(s).tone]]">{{
                stateOf(s).text
              }}</span>
              <span
                class="hidden text-muted-foreground tabular-nums sm:inline"
                >{{ s.lastSeen === null ? "—" : formatDay(s.lastSeen) }}</span
              >
              <InfoPopover
                :label="s.name"
                :unlocked-by="s.state === 'active' ? null : s.unlockedBy"
                :docs-path="s.docsPath"
                :testid="`received-info-${s.signal}`"
              >
                <p class="font-mono text-xs text-muted-foreground">
                  {{ s.signal }}
                </p>
                <p v-if="s.coverage">
                  {{ s.coverage.numerator }} of
                  {{ s.coverage.denominator }} carry it.
                </p>
                <p v-if="s.state === 'stopped' && s.lastSeen">
                  Figures that need it cover until {{ formatDay(s.lastSeen) }}.
                </p>
              </InfoPopover>
            </li>
          </ul>
        </section>

        <p
          v-if="notCollected.length > 0"
          class="flex items-center gap-1.5 px-1 text-sm text-muted-foreground"
          data-testid="not-collected"
        >
          Not collected yet:
          {{ notCollected.map((s) => s.name).join(", ") }}
          <InfoPopover
            label="not collected"
            text="This version of ctxflow does not record them; a later release does."
          />
        </p>
      </div>
    </UxShell>
  </div>
</template>
