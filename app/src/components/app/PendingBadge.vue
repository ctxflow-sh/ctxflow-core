<script setup lang="ts">
/** "Pending deletion" badge with the time left, the marker of anything in its grace period; "Deleting now" once its purge was started. */
import { Loader2Icon, TimerResetIcon } from "@lucide/vue";
import { computed } from "vue";
import { useClientNow } from "@/composables/useClientNow";
import { Badge } from "@/components/ui/badge";
import { formatTimeLeft } from "@/lib/format";

const props = defineProps<{
  /** ISO 8601 time at which the purge may start. */
  purgeAfter: string;
  /** Current time in ms; defaults to the browser clock after mount (no time left before). */
  now?: number;
  /** "Delete now" was confirmed: "Deleting now" replaces the badge and the time left. */
  purging?: boolean;
  /** Test id of the time left. */
  timeTestid: string;
}>();

const clientNow = useClientNow();
const timeLeft = computed(() =>
  formatTimeLeft(props.purgeAfter, props.now ?? clientNow.value),
);
</script>

<template>
  <span class="flex flex-wrap items-center gap-x-2.5 gap-y-1">
    <Badge
      variant="outline"
      class="border-destructive/50 bg-destructive/10 text-destructive"
      data-testid="pending-badge"
    >
      <Loader2Icon v-if="purging" class="animate-spin" aria-hidden="true" />
      <TimerResetIcon v-else aria-hidden="true" />
      {{ purging ? "Deleting now" : "Pending deletion" }}
    </Badge>
    <span
      v-if="!purging && timeLeft"
      class="text-sm font-semibold text-destructive"
      :data-testid="timeTestid"
      >{{ timeLeft }}</span
    >
  </span>
</template>
