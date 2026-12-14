<script setup lang="ts">
/** Small figure tile: label, big value, optional hint. */
defineProps<{
  label: string;
  value: string | number;
  hint?: string;
  tone?: "default" | "danger";
}>();
</script>

<template>
  <div
    class="rounded-lg border border-border bg-card p-4"
    data-testid="stat-tile"
  >
    <p class="text-xs text-muted-foreground">{{ label }}</p>
    <p
      :class="[
        'mt-1 text-2xl font-semibold tabular-nums',
        tone === 'danger' ? 'text-destructive' : '',
      ]"
      data-testid="stat-value"
    >
      {{ value }}
    </p>
    <p v-if="hint" class="mt-0.5 text-xs text-muted-foreground">{{ hint }}</p>
  </div>
</template>
