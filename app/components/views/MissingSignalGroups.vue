<script setup lang="ts">
/**
 * One quiet line per missing signal for the not-available items of a surface (R4 H10). The rule
 * lives in `groupBySignal` and `MissingSignalGroup`; every surface (usage metric cards, omissions
 * by kind, turn steps, the omission list of a turn) renders its groups through this component.
 */
import { SIGNAL_CAUSE, SIGNAL_SUBJECT, type SignalGroup } from "@/lib/signals";
import MissingSignalGroup from "@/components/views/MissingSignalGroup.vue";

defineProps<{
  groups: SignalGroup[];
  /** Plural noun of the items: "metrics", "omission kinds", "steps". */
  noun: string;
  /** What the group title says after the subject of the signal: "metrics", "omissions", "steps". */
  part: string;
  testid: string;
}>();
</script>

<template>
  <div v-if="groups.length > 0" class="flex flex-col gap-2">
    <MissingSignalGroup
      v-for="g in groups"
      :key="g.signal.signal"
      :signal="g.signal"
      :title="`${SIGNAL_SUBJECT[g.signal.signal]} ${part}`"
      :cause="`this environment ${SIGNAL_CAUSE[g.signal.signal]}`"
      :noun="noun"
      :items="g.items"
      :last-seen="g.signal.lastSeen ?? null"
      :testid="`${testid}-${g.signal.signal}`"
    />
  </div>
</template>
