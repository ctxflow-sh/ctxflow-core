<script setup lang="ts">
/** The notice of a verification that ended: the toast of every page (see useVerifyWatcher). */
import { CircleAlert, CircleCheck, X } from "@lucide/vue";
import { computed } from "vue";
import { Button } from "@/components/ui/button";
import type { LastVerification } from "@/lib/ledger-verify";

const props = defineProps<{
  last: Exclude<LastVerification, { kind: "none" }>;
}>();
const emit = defineEmits<{
  /** The user wants to see the event the chain fails at. */
  view: [seq: number];
  /** Asks the toast region to close this toast. */
  closeToast: [];
}>();

const failed = computed(() => props.last.kind !== "intact");
const testid = computed(() =>
  failed.value ? "ledger-verify-toast-failure" : "ledger-verify-toast-ok",
);
</script>

<template>
  <div
    :class="[
      'flex w-full items-start gap-2.5 rounded-lg border bg-popover p-3 text-sm text-popover-foreground shadow-lg',
      failed ? 'border-destructive' : 'border-border',
    ]"
    :data-testid="testid"
    :data-kind="last.kind"
  >
    <CircleAlert
      v-if="failed"
      class="mt-0.5 size-4 shrink-0 text-destructive"
      aria-hidden="true"
    />
    <CircleCheck
      v-else
      class="mt-0.5 size-4 shrink-0 text-success"
      aria-hidden="true"
    />
    <div class="min-w-0 flex-1 space-y-1">
      <p v-if="last.kind === 'intact'" class="font-medium">
        Chain verified up to event {{ last.upTo }}
      </p>
      <p v-else-if="last.kind === 'broken'" class="font-medium">
        The chain fails at event {{ last.seq }}: {{ last.reason }}
      </p>
      <p v-else class="font-medium">
        The verification did not finish: {{ last.reason }}
      </p>
      <p
        v-if="last.kind === 'intact' && last.fromSeq !== null"
        class="text-xs text-muted-foreground"
      >
        Verified from event {{ last.fromSeq }}: the retention removed the
        earlier events while it ran.
      </p>
    </div>
    <Button
      v-if="last.kind === 'broken'"
      variant="outline"
      size="xs"
      data-testid="ledger-verify-toast-view-event"
      @click="emit('view', last.seq)"
      >View event</Button
    >
    <button
      type="button"
      class="-m-1 shrink-0 rounded-sm p-1 text-muted-foreground hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
      aria-label="Close the notice"
      data-testid="ledger-verify-toast-close"
      @click="emit('closeToast')"
    >
      <X class="size-4" aria-hidden="true" />
    </button>
  </div>
</template>
