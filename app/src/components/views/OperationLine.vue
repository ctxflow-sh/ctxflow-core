<script setup lang="ts">
/**
 * One HTTP, database or MCP call: `POST /customers/1003 · api.example.com · 201 · 120 ms`,
 * its access mark (`write`, with `by method` for an HTTP method that decided it), a declared operation,
 * a failed call and "server side, unpaired" for an MCP call seen only from its server. The
 * JSON-RPC transport of an MCP call is folded under it. Never content: the DTO carries none.
 */
import { formatDateTime } from "@/lib/format";
import OperationMark from "@/components/views/OperationMark.vue";
import { operationText } from "@/lib/turn-view";
import type { AnalyticsOperationView as OperationView } from "@/generated/api/types.gen";

defineProps<{
  op: OperationView;
  /** Show when the call started (App calls, where no turn dates it). */
  showTime?: boolean;
}>();
</script>

<template>
  <li
    class="flex flex-col gap-1 py-1.5 text-sm"
    data-testid="operation"
    :data-protocol="op.protocol"
    :data-access="op.access"
    :data-method="op.method ?? ''"
    :data-status="op.status ?? 'unknown'"
  >
    <div class="flex flex-wrap items-baseline gap-x-2 gap-y-1">
      <span
        class="min-w-0 [overflow-wrap:anywhere]"
        data-testid="operation-text"
        >{{ operationText(op) }}</span
      >
      <span
        v-if="showTime"
        class="text-xs text-muted-foreground"
        data-testid="operation-time"
        >{{ formatDateTime(op.startedAt) }}</span
      >
      <OperationMark :op="op" kind="failed" />
      <OperationMark :op="op" kind="access" />
      <OperationMark :op="op" kind="declared" />
      <OperationMark :op="op" kind="unpaired" />
      <OperationMark :op="op" kind="span" />
      <OperationMark :op="op" kind="ledger" />
    </div>
    <details
      v-if="op.transport.length > 0"
      class="text-xs text-muted-foreground"
      data-testid="operation-transport"
    >
      <summary class="cursor-pointer">
        transport · {{ op.transport.length }}
        {{ op.transport.length === 1 ? "call" : "calls" }}
      </summary>
      <ul class="mt-1 pl-4">
        <OperationLine v-for="t in op.transport" :key="t.id" :op="t" />
      </ul>
    </details>
  </li>
</template>
