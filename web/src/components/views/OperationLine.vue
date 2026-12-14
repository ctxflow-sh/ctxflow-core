<script setup lang="ts">
/**
 * One HTTP, database or MCP call: `POST /customers/1003 · api.example.com · 201 · 120 ms`,
 * its access mark (`write`, with `by method` for an HTTP method that decided it), a declared operation,
 * a failed call and "server side, unpaired" for an MCP call seen only from its server. The
 * JSON-RPC transport of an MCP call is folded under it. Never content: the DTO carries none.
 */

import { RouterLink } from "vue-router";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import type { OperationView } from "#shared/call-operations";
import { formatDateTime } from "@/lib/format";
import { Badge } from "@/components/ui/badge";
import { spanTo } from "@/lib/trace-links";
import { accessMark, operationText } from "@/lib/turn-view";

const pathOf = useEnvPathOf();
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
      <span
        v-if="op.status === 'error'"
        class="text-sm font-medium text-destructive"
        data-testid="operation-failed"
        >Failed</span
      >
      <Badge
        v-if="op.access === 'write'"
        variant="outline"
        data-testid="operation-access"
        data-access="write"
        >{{ accessMark(op) }}</Badge
      >
      <span
        v-else
        class="text-xs text-muted-foreground"
        data-testid="operation-access"
        :data-access="op.access"
        >{{ accessMark(op) }}</span
      >
      <span
        v-if="op.declaredOperation !== null"
        class="text-xs text-muted-foreground"
        data-testid="operation-declared"
        >declared {{ op.declaredOperation }}</span
      >
      <span
        v-if="op.protocol === 'mcp' && op.sides.join() === 'server'"
        class="text-xs text-muted-foreground"
        data-testid="operation-unpaired"
        >server side, unpaired</span
      >
      <RouterLink
        :to="spanTo(pathOf, op.span)"
        class="text-xs text-primary underline-offset-2 hover:underline"
        data-testid="operation-span-link"
        >span</RouterLink
      >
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
