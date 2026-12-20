<script setup lang="ts">
/**
 * The link to one event of the ledger viewer by its seq. It renders nothing when the seq is not
 * known (null), so a caller can pass the `ledgerSeq` of a read as it is.
 */
import { RouterLink } from "vue-router";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { ledgerTo } from "@/lib/trace-links";

withDefaults(
  defineProps<{
    /** A ledger seq; null hides the link. Never a turn position or a content hash. */
    seq: number | null;
    label?: string;
    testid?: string;
  }>(),
  { label: "View in ledger", testid: "ledger-link" },
);
const pathOf = useEnvPathOf();
</script>

<template>
  <RouterLink
    v-if="seq !== null"
    :to="ledgerTo(pathOf, { seq })"
    class="text-xs text-primary underline-offset-2 hover:underline"
    :data-testid="testid"
    @click.stop
    >{{ label }}</RouterLink
  >
</template>
