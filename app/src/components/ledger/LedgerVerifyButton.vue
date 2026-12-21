<script setup lang="ts">
/** "Verify chain" of the ledger page: for owners and admins; it says "Verifying…" while a run is in progress. */
import { Pause, ShieldCheck } from "@lucide/vue";
import { computed } from "vue";
import { Button } from "@/components/ui/button";
import { injectLedgerVerify } from "@/composables/useLedgerVerify";
import { limitText } from "@/lib/ledger-verify";

const verify = injectLedgerVerify();

const state = computed<"idle" | "active" | "paused" | "limit">(() => {
  if (verify.activity === "paused") return "paused";
  if (verify.activity !== null || verify.starting) return "active";
  return verify.limited ? "limit" : "idle";
});
const limitLine = computed(() =>
  verify.limit === null || verify.now === null
    ? ""
    : limitText(verify.limit, verify.now),
);

/** A button that is aria-disabled stays focusable, so it does nothing here. */
function press(): void {
  if (state.value === "idle") void verify.start();
}
</script>

<template>
  <Button
    v-if="verify.canStart"
    variant="outline"
    :disabled="state === 'active' || state === 'paused'"
    :aria-disabled="state === 'limit' ? 'true' : undefined"
    :aria-describedby="state === 'limit' ? 'ledger-verify-limit' : undefined"
    :title="state === 'limit' ? limitLine : undefined"
    data-testid="ledger-verify"
    :data-state="state"
    @click="press"
  >
    <Pause v-if="state === 'paused'" aria-hidden="true" />
    <span
      v-else-if="state === 'active'"
      class="size-4 animate-spin rounded-full border-2 border-current border-t-transparent motion-reduce:animate-none"
      aria-hidden="true"
    />
    <ShieldCheck v-else aria-hidden="true" />
    {{
      state === "active" || state === "paused" ? "Verifying…" : "Verify chain"
    }}
  </Button>
</template>
