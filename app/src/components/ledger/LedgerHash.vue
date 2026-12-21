<script setup lang="ts">
/** A whole hash (64 hex) with its first 8 characters in bold and a button that copies it; `—` when there is none. */
import LedgerCopyButton from "@/components/ledger/LedgerCopyButton.vue";

defineProps<{
  value: string | null;
  /** What the hash is, for the button ("hash", "previous hash"). */
  label: string;
  /** `data-testid` of the copy button. */
  copyTestid: string;
}>();
</script>

<template>
  <span v-if="value === null" class="text-muted-foreground">—</span>
  <span v-else class="flex items-start gap-1">
    <code
      class="flex-1 font-mono text-xs leading-relaxed break-all text-muted-foreground"
      ><b class="font-semibold text-foreground">{{ value.slice(0, 8) }}</b
      >{{ value.slice(8) }}</code
    >
    <LedgerCopyButton :value="value" :label="label" :testid="copyTestid" />
  </span>
</template>
