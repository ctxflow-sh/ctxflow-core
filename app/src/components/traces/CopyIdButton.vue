<script setup lang="ts">
/** A small icon button that copies a trace or span id; its label names the id for screen readers. */
import { Copy } from "@lucide/vue";
import { useClipboard } from "@vueuse/core";

defineProps<{
  /** What the id is, e.g. "trace" or "span". */
  kind: "trace" | "span";
  value: string;
}>();
const { copy } = useClipboard();
</script>

<template>
  <button
    type="button"
    class="relative z-10 shrink-0 rounded text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
    :aria-label="`Copy ${kind} ID ${value}`"
    :title="value"
    :data-testid="`copy-${kind}-id`"
    @click="copy(value)"
  >
    <Copy class="size-3.5" aria-hidden="true" />
  </button>
</template>
