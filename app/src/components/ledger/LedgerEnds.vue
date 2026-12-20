<script setup lang="ts">
/** The two ends of the chain: its head, and the floor the retention left (or that nothing was removed). */
import { formatDate } from "#shared/format-time";
import { shortHash } from "@/lib/format";
import type {
  LedgerFloorBody,
  LedgerHeadBody,
} from "@/generated/api/types.gen";

defineProps<{
  head: LedgerHeadBody;
  floor: LedgerFloorBody | null;
  retentionFrom: string | null;
  /** Days of the retention of the environment; null when it keeps everything. */
  retentionDays: number | null;
}>();
defineEmits<{ openHead: [] }>();

/** "the retention of 30 days". */
function retentionOf(days: number | null): string {
  return days === null ? "the retention" : `the retention of ${days} days`;
}
</script>

<template>
  <div
    class="flex flex-wrap items-center gap-x-5 gap-y-1 border-b border-border px-4 py-1.5 text-xs text-muted-foreground"
    data-testid="ledger-ends"
  >
    <span class="inline-flex items-baseline gap-1.5" data-testid="ledger-head">
      Head
      <b v-if="head.hash === null" class="font-medium text-foreground">none</b>
      <template v-else>
        <b class="font-medium text-foreground">seq {{ head.seq }}</b>
        <code class="font-mono text-foreground">{{
          shortHash(head.hash)
        }}</code>
        <button
          type="button"
          class="text-primary hover:underline"
          data-testid="ledger-head-open"
          @click="$emit('openHead')"
        >
          Open
        </button>
      </template>
    </span>
    <span
      v-if="floor !== null"
      class="inline-flex flex-wrap items-baseline gap-x-1.5"
      data-testid="ledger-floor"
    >
      Floor
      <b class="font-medium text-foreground">seq {{ floor.seq }}</b>
      <code class="font-mono text-foreground">{{ shortHash(floor.hash) }}</code>
      <template v-if="retentionFrom !== null">
        <span>·</span> Kept since
        <b class="font-medium text-foreground">{{
          formatDate(retentionFrom)
        }}</b>, older events were removed by {{ retentionOf(retentionDays) }}
      </template>
      <template v-else
        >· Older events were removed by an earlier retention</template
      >
    </span>
    <span v-else-if="head.hash === null" data-testid="ledger-floor"
      >No floor: nothing was removed</span
    >
    <span v-else-if="retentionFrom === null" data-testid="ledger-floor"
      >No floor: this environment keeps every event</span
    >
    <span v-else data-testid="ledger-floor"
      >No floor yet · Kept since
      <b class="font-medium text-foreground">{{
        formatDate(retentionFrom)
      }}</b>, older events are hidden by {{ retentionOf(retentionDays) }}</span
    >
  </div>
</template>
