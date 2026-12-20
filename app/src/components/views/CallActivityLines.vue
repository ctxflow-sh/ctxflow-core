<script setup lang="ts">
/**
 * What a tool call, or "Outside a tool", did: its operations in order and the records it
 * wrote (`wrote orders · 1003 v8`, each opens its write). Always visible: no call is hidden behind a fold.
 */
import OperationLine from "@/components/views/OperationLine.vue";
import RecordWriteLine from "@/components/views/RecordWriteLine.vue";
import type {
  AnalyticsRecordWriteBody as RecordWriteView,
  AnalyticsCallActivityBody as CallActivity,
} from "@/generated/api/types.gen";

const props = defineProps<{ activity: CallActivity }>();

/** The records one `data.write` span wrote: a line opens with its siblings listed. */
const siblingsOf = (w: RecordWriteView): RecordWriteView[] =>
  w.span === null
    ? [w]
    : props.activity.writes.filter((o) => o.span?.spanRef === w.span?.spanRef);
</script>

<template>
  <ul class="divide-y divide-border/60" data-testid="call-activity">
    <OperationLine v-for="op in activity.operations" :key="op.id" :op="op" />
    <RecordWriteLine
      v-for="(w, i) in activity.writes"
      :key="`${w.sourceId}-${i}`"
      :w="w"
      :siblings="siblingsOf(w)"
    />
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
