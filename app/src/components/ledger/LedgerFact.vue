<script setup lang="ts">
/** One fact of the event detail: its name and, in the default slot, its value. */
defineProps<{
  label: string;
  /** `data-testid` of the value. */
  testid?: string;
  /** Extra classes of the value. */
  valueClass?: string;
}>();
</script>

<template>
  <div
    class="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-3 border-t border-border py-2 [&>dd]:min-w-0 [&>dt]:text-muted-foreground"
  >
    <dt>{{ label }}</dt>
    <dd :class="valueClass" :data-testid="testid"><slot /></dd>
  </div>
</template>
