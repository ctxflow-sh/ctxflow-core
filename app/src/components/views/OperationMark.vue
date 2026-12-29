<script setup lang="ts">
/**
 * One mark of an operation, shared by its line and by the table row of App calls: the declared
 * operation, "server side, unpaired", a failed call, its access (`write` as a badge) or the link to
 * its span.
 */
import { RouterLink } from "vue-router";
import { Badge } from "@/components/ui/badge";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { spanTo } from "@/lib/trace-links";
import { accessMark } from "@/lib/operation-text";
import type { AnalyticsOperationView as OperationView } from "@/generated/api/types.gen";

const pathOf = useEnvPathOf();
defineProps<{
  op: OperationView;
  kind: "declared" | "unpaired" | "failed" | "access" | "span" | "ledger";
}>();
</script>

<template>
  <span
    v-if="kind === 'failed' && op.status === 'error'"
    class="font-medium text-destructive"
    data-testid="operation-failed"
    >Failed</span
  >
  <Badge
    v-else-if="kind === 'access' && op.access === 'write'"
    variant="outline"
    data-testid="operation-access"
    data-access="write"
    >{{ accessMark(op) }}</Badge
  >
  <span
    v-else-if="kind === 'access'"
    class="text-xs text-muted-foreground"
    data-testid="operation-access"
    :data-access="op.access"
    >{{ accessMark(op) }}</span
  >
  <span
    v-else-if="kind === 'declared' && op.declaredOperation !== null"
    class="text-xs text-muted-foreground"
    data-testid="operation-declared"
    >declared {{ op.declaredOperation }}</span
  >
  <span
    v-else-if="
      kind === 'unpaired' &&
      op.protocol === 'mcp' &&
      op.sides.join() === 'server'
    "
    class="text-xs text-muted-foreground"
    data-testid="operation-unpaired"
    >server side, unpaired</span
  >
  <RouterLink
    v-else-if="kind === 'span'"
    :to="spanTo(pathOf, op.span)"
    class="rounded-sm text-xs text-primary underline-offset-2 outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
    data-testid="operation-span-link"
    >span</RouterLink
  >
  <LedgerSeqLink
    v-else-if="kind === 'ledger'"
    :seq="op.span.ledgerSeq"
    label="ledger"
    testid="operation-ledger-link"
  />
</template>
