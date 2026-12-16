<script setup lang="ts">
/**
 * One setting: label and description on the left, the control on the right (at most 520 px). From `md`
 * two columns; below, stacked. Closed by a bottom border.
 */
defineProps<{
  label: string;
  description?: string;
  /** `for` of the control's label, when the control is a single field. */
  for?: string;
}>();
</script>

<template>
  <div
    class="grid gap-x-8 gap-y-2 border-b border-border px-3.5 py-3 md:grid-cols-[minmax(0,1fr)_minmax(0,520px)] md:items-center"
    data-testid="settings-row"
  >
    <div class="min-w-0">
      <component
        :is="$props.for ? 'label' : 'p'"
        :for="$props.for"
        class="text-sm font-medium"
        >{{ label }}</component
      >
      <p v-if="description" class="mt-0.5 text-xs text-muted-foreground">
        {{ description }}
      </p>
    </div>
    <div class="min-w-0"><slot /></div>
  </div>
</template>
