<script setup lang="ts">
/**
 * "Not measured here" as one plain line: what is missing in words, with the reason, what unlocks it
 * and the signal codes behind the (i). The framed version of this state is `UnavailableBanner`.
 */
import { PlugZap } from "@lucide/vue";
import { plainCodes } from "@/lib/signals";
import InfoPopover from "@/components/views/InfoPopover.vue";
import type { MissingSignal } from "@/components/views/UnavailableBanner.vue";

defineProps<{
  /** The plain sentence, e.g. "Stale context is not measured here. It needs source reads from the ingestion." Replaced by the default slot when given. */
  text?: string;
  /** Accessible name of the (i); without it there is no (i). */
  label?: string;
  /** Server reason, shown in the (i). */
  reason?: string | null;
  /** What unlocks it, shown in the (i). */
  unlockedBy?: string | null;
  /** Signals the environment lacks, listed in the (i) with what unlocks each. */
  missing?: MissingSignal[];
  testid: string;
}>();
</script>

<template>
  <div
    class="flex items-center gap-2 rounded-lg border border-dashed border-warning/50 bg-warning/5 px-4 py-3 text-sm"
    :data-testid="testid"
  >
    <PlugZap class="size-4 shrink-0 text-warning" aria-hidden="true" />
    <p>
      <slot>{{ text }}</slot>
    </p>
    <InfoPopover
      v-if="label"
      :label="label"
      :text="reason"
      :unlocked-by="unlockedBy"
      class="ml-auto"
      :testid="`${testid}-info`"
    >
      <ul v-if="missing && missing.length > 0" class="flex flex-col gap-1">
        <li
          v-for="m in missing"
          :key="m.signal"
          :data-testid="`unlock-${m.signal}`"
        >
          {{ m.name }}:
          <span class="text-muted-foreground">{{
            plainCodes(m.unlockedBy)
          }}</span>
        </li>
      </ul>
    </InfoPopover>
  </div>
</template>
