<script setup lang="ts">
/**
 * What the environment sends, grouped as agent and observers: one status word per row (receiving,
 * stopped N d, never received) and the signal code, coverage and what it unlocks behind the (i).
 * The signals this version does not collect are one line under the groups. The state, the stopped
 * days and the unlocks come from the API; the UI only shows them.
 */
import type {
  EnvironmentCapabilities,
  SignalCapability,
  SignalId,
  SignalState,
} from "#shared/capabilities";
import type { SignalUnlock } from "#shared/data-views";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { Badge } from "@/components/ui/badge";
import { formatDateTime, formatDay } from "@/lib/format";
import { TONE_TEXT, type StateTone } from "@/lib/state-tone";

const props = defineProps<{ caps: EnvironmentCapabilities }>();

const AGENT: readonly SignalId[] = ["S1", "S2", "S3", "S4", "S5", "S6", "S7"];
const OBSERVERS: readonly SignalId[] = ["S9", "S10"];

const groups = computed(() =>
  [
    { id: "agent", label: "From the agent", signals: AGENT },
    { id: "observers", label: "From the observers", signals: OBSERVERS },
  ].map((g) => ({
    ...g,
    rows: props.caps.signals.filter((s) => g.signals.includes(s.signal)),
  })),
);
const notCollected = computed(() =>
  props.caps.signals.filter((s) => s.state === "not_collected"),
);

const WORD: Record<SignalState, { text: string; tone: StateTone }> = {
  active: { text: "receiving", tone: "ok" },
  stopped: { text: "stopped", tone: "attention" },
  never_seen: { text: "never received", tone: "neutral" },
  not_collected: { text: "not collected", tone: "neutral" },
};
/** The one state word of a row and its tone. */
function stateOf(s: SignalCapability): { text: string; tone: StateTone } {
  const word = WORD[s.state];
  return s.state === "stopped"
    ? { ...word, text: `stopped ${s.stoppedDaysAgo ?? "?"} d` }
    : word;
}
const DOT: Record<StateTone, string> = {
  ok: "bg-success",
  attention: "border-2 border-warning",
  failed: "bg-destructive",
  neutral: "border-2 border-muted-foreground/60",
};
const KIND_LABEL: Record<SignalUnlock["kind"], string> = {
  metric: "metric",
  omission: "omission",
  view: "view",
};
</script>

<template>
  <div class="flex flex-col gap-4 sm:gap-5" data-testid="signals-view">
    <section
      v-for="g in groups"
      :key="g.id"
      class="rounded-lg border border-border bg-card"
      :data-testid="`received-${g.id}`"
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
          <span
            :class="['tabular-nums', TONE_TEXT[stateOf(s).tone]]"
            data-testid="received-state"
            >{{ stateOf(s).text }}</span
          >
          <span
            class="hidden text-muted-foreground tabular-nums sm:inline"
            :title="s.emitsOnChange ? 'Last event' : 'Last seen'"
            data-testid="received-last-seen"
            >{{ s.lastSeen === null ? "—" : formatDay(s.lastSeen) }}</span
          >
          <InfoPopover
            :label="s.name"
            :unlocked-by="s.state === 'active' ? null : s.unlockedBy"
            :docs-path="s.docsPath"
            :code="s.signal"
            :testid="`received-info-${s.signal}`"
          >
            <p
              class="font-mono text-xs text-muted-foreground"
              data-testid="received-code"
            >
              {{ s.signal }}
            </p>
            <p v-if="s.coverage" data-testid="received-coverage">
              {{ s.coverage.numerator }} of {{ s.coverage.denominator }} carry
              it.
            </p>
            <p v-if="s.state === 'stopped'" data-testid="signal-stopped">
              Stopped {{ s.stoppedDaysAgo }} days ago while turns keep arriving.
              Figures that need it cover until
              {{ s.lastSeen ? formatDay(s.lastSeen) : "" }}. Check the
              instrumentation of the agent.
            </p>
            <p
              v-if="s.firstSeen"
              class="text-muted-foreground"
              data-testid="signal-first-seen"
            >
              First seen {{ formatDateTime(s.firstSeen) }} UTC
            </p>
            <p
              v-if="s.emitsOnChange && s.state === 'active'"
              class="text-muted-foreground"
              data-testid="signal-on-change-note"
            >
              Sent on changes only: a quiet period is not a stop.
            </p>
            <div v-if="s.unlocks.length > 0">
              <p class="mb-1 text-xs text-muted-foreground">
                {{ s.state === "active" ? "Enables" : "Would enable" }}
              </p>
              <ul class="flex flex-wrap gap-1.5">
                <li v-for="u in s.unlocks" :key="`${u.kind}-${u.id}`">
                  <Badge
                    variant="outline"
                    class="gap-1.5 font-normal"
                    data-testid="unlock-chip"
                    :data-kind="u.kind"
                    ><span
                      class="font-mono text-[10px] text-muted-foreground"
                      >{{ KIND_LABEL[u.kind] }}</span
                    >{{ u.label }}</Badge
                  >
                </li>
              </ul>
            </div>
          </InfoPopover>
        </li>
      </ul>
    </section>

    <p
      v-if="notCollected.length > 0"
      class="flex items-center gap-1.5 px-1 text-sm text-muted-foreground"
      data-testid="not-collected"
    >
      Not collected yet: {{ notCollected.map((s) => s.name).join(", ") }}
      <InfoPopover label="not collected" testid="not-collected-info">
        <p
          v-for="s in notCollected"
          :key="s.signal"
          data-testid="signal-not-collected"
          :data-signal="s.signal"
        >
          <span class="font-medium">{{ s.name }}</span>
          <span class="font-mono text-xs text-muted-foreground">
            {{ s.signal }}</span>: {{ s.unlockedBy }}
        </p>
      </InfoPopover>
    </p>
  </div>
</template>
