<script setup lang="ts">
/**
 * One open warning line for the signals that stopped while turns keep arriving. The figures the
 * server computed stay on screen: they cover until the last event of the signal. The signal is
 * named, its code sits in the (i).
 */
import { TriangleAlert } from "@lucide/vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { formatDay } from "@/lib/format";
import type { StoppedSignal } from "@/lib/signals";

defineProps<{ signals: StoppedSignal[] }>();
</script>

<template>
  <p
    v-if="signals.length > 0"
    class="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-md border border-warning/60 bg-warning/5 px-3 py-1.5 text-[13px] text-warning"
    data-testid="stopped-signals"
  >
    <TriangleAlert class="size-3.5 shrink-0" aria-hidden="true" />
    <span
      v-for="s in signals"
      :key="s.signal"
      class="inline-flex items-center gap-1"
      data-testid="stopped-signal"
      :data-signal="s.signal"
      >{{ s.name }} stopped {{ s.daysAgo }} d · figures cover until
      {{ formatDay(s.lastSeen) }}
      <InfoPopover
        :label="s.name"
        :code="s.signal"
        :testid="`stopped-info-${s.signal}`"
      >
        <p class="font-mono text-xs text-muted-foreground">{{ s.signal }}</p>
        <p>
          Not seen for {{ s.daysAgo }} days while turns keep arriving. Check the
          instrumentation of the agent.
        </p>
      </InfoPopover></span
    >
  </p>
</template>
