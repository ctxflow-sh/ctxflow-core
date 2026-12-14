<script setup lang="ts">
/**
 * "Not available" state of a view or a part of it. Says what is missing and which integration
 * unlocks it (`unlockedBy` of the capabilities, or the `reason` of a metric). Never a zero.
 */
import { withDefaults } from "vue";
import { PlugZap } from "@lucide/vue";
import type { SignalId } from "#shared/capabilities";
import DocLinkedText from "@/components/views/DocLinkedText.vue";

export interface MissingSignal {
  signal: SignalId;
  name: string;
  unlockedBy: string;
}

withDefaults(
  defineProps<{
    /** What is not available, e.g. "Actions per user". */
    what: string;
    /** Signals the thing needs that the environment lacks. */
    missing?: MissingSignal[];
    /** Server reason text (metric / omission kind), shown when there is no signal list. */
    reason?: string | null;
    /** Inline variant for a tile or a table cell group: no frame. */
    compact?: boolean;
    testid?: string;
  }>(),
  {
    missing: () => [],
    reason: null,
    compact: false,
    testid: "unavailable-banner",
  },
);
</script>

<template>
  <div
    :data-testid="testid"
    :data-what="what"
    :class="
      compact
        ? 'flex flex-col gap-1.5'
        : 'rounded-lg border border-dashed border-warning/50 bg-warning/5 p-4'
    "
  >
    <div class="flex items-center gap-2">
      <PlugZap class="size-4 shrink-0 text-warning" aria-hidden="true" />
      <p class="text-sm font-medium">
        {{ what }}
        <span class="font-normal text-muted-foreground">is not available</span>
      </p>
    </div>
    <ul v-if="missing.length > 0" class="mt-1 flex flex-col gap-2 text-sm">
      <li
        v-for="m in missing"
        :key="m.signal"
        class="flex flex-wrap items-baseline gap-x-2"
        :data-testid="`unlock-${m.signal}`"
      >
        <span
          class="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-foreground"
          >{{ m.name }}</span
        >
        <span class="text-muted-foreground"
          >unlocked by
          <span class="text-foreground"
            ><DocLinkedText :text="m.unlockedBy" :code="m.signal" /></span
        ></span>
      </li>
    </ul>
    <p
      v-else-if="reason"
      class="text-sm text-muted-foreground"
      data-testid="unavailable-reason"
    >
      <DocLinkedText :text="reason" />
    </p>
  </div>
</template>
