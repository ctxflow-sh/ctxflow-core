<script setup lang="ts">
/**
 * Signals S1 to S11 of an environment: state, last seen, coverage and what each one unlocks. The
 * state, the "stopped" days and the unlocks come from the API; the UI only shows them.
 */
import { Hourglass, Unlock } from "@lucide/vue";
import {
  SIGNAL_CATALOG,
  type EnvironmentCapabilities,
  type SignalState,
} from "#shared/capabilities";
import type { SignalUnlock } from "#shared/data-views";
import InfoPopover from "@/components/views/InfoPopover.vue";
import StatusChip, { type ChipKind } from "@/components/views/StatusChip.vue";
import { Badge } from "@/components/ui/badge";
import { formatDateTime } from "@/lib/format";

const props = defineProps<{ caps: EnvironmentCapabilities }>();
/** No turn ever reached the core: the whole list is "never seen". */
const noSpans = computed(
  () => props.caps.signals.find((s) => s.signal === "S1")?.present !== true,
);

const CHIP: Record<SignalState, ChipKind> = {
  active: "ok",
  stopped: "stopped",
  never_seen: "never",
  not_collected: "not-collected",
};
const ROW: Record<SignalState, string> = {
  active: "border-border bg-card",
  stopped: "border-warning/60 bg-warning/5",
  never_seen: "border-dashed border-border bg-muted/20",
  not_collected: "border-dashed border-border bg-muted/20",
};
const KIND_LABEL: Record<SignalUnlock["kind"], string> = {
  metric: "metric",
  omission: "omission",
  view: "view",
};
</script>

<template>
  <div class="flex flex-col gap-3" data-testid="signals-view">
    <p
      v-if="noSpans"
      class="flex items-center gap-2 rounded-lg border border-dashed border-border bg-muted/20 px-4 py-3 text-sm text-muted-foreground"
      data-testid="signals-empty"
    >
      <Hourglass class="size-4" aria-hidden="true" /> No spans yet
    </p>
    <ul class="flex flex-col gap-1.5">
      <li
        v-for="s in caps.signals"
        :key="s.signal"
        :class="[
          'grid grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-x-4 gap-y-1 rounded-lg border px-4 py-2.5 sm:grid-cols-[minmax(0,1fr)_9rem_8rem_5rem_6.5rem_1.5rem]',
          ROW[s.state],
        ]"
        :data-testid="`signal-${s.signal}`"
        :data-state="s.state"
      >
        <p class="flex min-w-0 items-center gap-2">
          <span class="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px]">{{
            s.signal
          }}</span>
          <span class="truncate font-medium">{{ s.name }}</span>
        </p>

        <StatusChip
          :kind="CHIP[s.state]"
          :label="
            s.state === 'stopped' ? `stopped ${s.stoppedDaysAgo} d` : undefined
          "
          data-testid="signal-state"
        />

        <span
          class="hidden text-xs text-muted-foreground tabular-nums sm:inline"
          :title="s.emitsOnChange ? 'Last event' : 'Last seen'"
          data-testid="signal-last-seen"
          >{{
            s.collected && s.lastSeen ? formatDateTime(s.lastSeen) : ""
          }}</span
        >

        <span
          class="hidden text-right text-xs tabular-nums sm:inline"
          data-testid="signal-coverage"
          >{{
            s.coverage
              ? `${s.coverage.numerator}/${s.coverage.denominator}`
              : ""
          }}</span
        >

        <span
          class="hidden items-center gap-1 text-xs sm:flex"
          data-testid="signal-unlocks"
        >
          <template v-if="s.unlocks.length > 0">
            <Unlock
              class="size-3.5"
              :class="
                s.state === 'active' ? 'text-success' : 'text-muted-foreground'
              "
              aria-hidden="true"
            /><span class="tabular-nums">{{ s.unlocks.length }}</span>
          </template>
          <span v-else class="text-muted-foreground">Nothing yet</span>
        </span>

        <InfoPopover
          :label="`${s.signal} ${s.name}`"
          :unlocked-by="
            s.collected && s.state !== 'active'
              ? SIGNAL_CATALOG[s.signal].unlockedBy
              : null
          "
          :docs-path="s.docsPath"
          :code="s.signal"
          :testid="`signal-info-${s.signal}`"
        >
          <p v-if="s.state === 'stopped'" data-testid="signal-stopped">
            Stopped {{ s.stoppedDaysAgo }} days ago, while turns keep arriving.
            Last seen {{ s.lastSeen ? formatDateTime(s.lastSeen) : "" }} UTC.
            Check the instrumentation of the agent.
          </p>
          <p
            v-if="!s.collected"
            class="text-muted-foreground"
            data-testid="signal-not-collected"
          >
            {{ s.unlockedBy }}
          </p>
          <p
            v-if="s.collected && s.firstSeen"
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
                  ><span class="font-mono text-[10px] text-muted-foreground">{{
                    KIND_LABEL[u.kind]
                  }}</span
                  >{{ u.label }}</Badge
                >
              </li>
            </ul>
          </div>
        </InfoPopover>
      </li>
    </ul>
  </div>
</template>
