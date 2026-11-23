<script setup lang="ts">
/**
 * Mark of one chunk's source state (C6). Four states with four looks: unknown and ambiguous are
 * never styled like current, and always carry their reason.
 */
import { CircleCheck, CircleHelp, History, Split } from "@lucide/vue";
import { C6_LABEL, type C6Reason, type C6State } from "@/design/lineage";

defineProps<{ state: C6State; reason: C6Reason }>();

const LOOK: Record<C6State, string> = {
  current: "border-success/40 bg-success/10 text-success",
  stale: "border-destructive/50 bg-destructive/10 text-destructive",
  ambiguous: "border-warning/50 bg-warning/10 text-warning",
  unknown: "border-dashed border-border bg-transparent text-muted-foreground",
};
</script>

<template>
  <span
    :class="[
      'inline-flex w-fit items-center gap-1.5 rounded-full border px-2 py-0.5 text-xs font-medium whitespace-nowrap',
      LOOK[state],
    ]"
    data-testid="lineage-badge"
    :data-state="state"
    :data-reason="reason"
  >
    <CircleCheck v-if="state === 'current'" class="size-3" aria-hidden="true" />
    <History v-else-if="state === 'stale'" class="size-3" aria-hidden="true" />
    <Split
      v-else-if="state === 'ambiguous'"
      class="size-3"
      aria-hidden="true"
    />
    <CircleHelp v-else class="size-3" aria-hidden="true" />
    {{ C6_LABEL[state] }}
    <span class="font-mono text-[10px] font-normal opacity-80">{{
      reason
    }}</span>
  </span>
</template>
