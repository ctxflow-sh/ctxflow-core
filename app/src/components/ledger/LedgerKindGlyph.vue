<script setup lang="ts">
/** The shape of an event kind (span: bar, resource: square, scope: diamond); dashed when its payload was erased. */
import type { LedgerKind } from "@/lib/ledger";

defineProps<{ kind: LedgerKind; erased?: boolean }>();
</script>

<template>
  <span
    aria-hidden="true"
    :class="[
      'inline-block shrink-0',
      kind === 'span' && 'h-3 w-[3px] rounded-sm',
      kind === 'resource' && 'size-2 rounded-xs',
      kind === 'scope' && 'size-2 rotate-45 rounded-[1px]',
      erased
        ? 'bg-transparent outline-[1.5px] -outline-offset-[1.5px] outline-muted-foreground outline-dashed'
        : 'bg-primary',
    ]"
  />
</template>
