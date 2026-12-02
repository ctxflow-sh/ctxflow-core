<script setup lang="ts">
/** A line that says the call window is shorter than the range picked (D18: 30 days at most). Nothing without a note. */
defineProps<{ note: string | null }>();
</script>

<template>
  <p
    v-if="note !== null"
    class="mb-4 rounded-lg border border-dashed border-border px-3 py-2 text-sm text-muted-foreground"
    data-testid="window-note"
  >
    {{ note }}
  </p>
</template>
