<script setup lang="ts">
/**
 * What a tool call, or "Outside a tool", did (6-2): its operations in order and the records it
 * wrote (`wrote orders · 1003 v8`). Always visible: no call is hidden behind a fold (D1).
 */
import type { CallActivity } from "#shared/call-operations";
import OperationLine from "@/components/views/OperationLine.vue";
import { writeText } from "@/lib/turn-view";

defineProps<{ activity: CallActivity }>();
</script>

<template>
  <ul class="divide-y divide-border/60" data-testid="call-activity">
    <OperationLine v-for="op in activity.operations" :key="op.id" :op="op" />
    <li
      v-for="(w, i) in activity.writes"
      :key="`${w.sourceId}-${i}`"
      class="py-1.5 text-sm"
      data-testid="record-write"
      :data-record="w.sourceId"
      :data-version="w.version ?? ''"
      :data-writer="w.writer"
    >
      {{ writeText(w) }}
    </li>
    <li
      v-if="activity.transport.length > 0"
      class="py-1.5 text-xs text-muted-foreground"
      data-testid="call-transport"
    >
      <details>
        <summary class="cursor-pointer">
          transport · {{ activity.transport.length }}
          {{ activity.transport.length === 1 ? "call" : "calls" }}
        </summary>
        <ul class="mt-1 pl-4">
          <OperationLine v-for="t in activity.transport" :key="t.id" :op="t" />
        </ul>
      </details>
    </li>
  </ul>
</template>
