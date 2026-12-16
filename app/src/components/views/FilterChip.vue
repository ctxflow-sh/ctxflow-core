<script setup lang="ts">
/** A removable chip for one active filter: the label, an X, and the whole chip clears the filter. */
import { X } from "@lucide/vue";

defineProps<{
  label: string;
  /** `data-testid` of the chip. */
  testid: string;
}>();
defineEmits<{ remove: [] }>();
</script>

<template>
  <button
    type="button"
    class="inline-flex h-7 max-w-48 shrink-0 items-center gap-1 rounded-md bg-secondary px-2 text-xs"
    :aria-label="`Remove filter ${label}`"
    :data-testid="testid"
    @click="$emit('remove')"
  >
    <span class="truncate">{{ label }}</span><X
      class="size-3.5 shrink-0 text-muted-foreground"
      aria-hidden="true"
    />
  </button>
</template>
