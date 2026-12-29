<script setup lang="ts">
/**
 * What the last action of a settings section did. A live region, so the paragraph is rendered also while there is
 * nothing to say.
 */
defineProps<{ text: string; testid: string }>();
</script>

<template>
  <p
    role="status"
    :class="text && 'border-b border-border px-3.5 py-2 text-sm text-success'"
    :data-testid="testid"
  >
    {{ text }}
  </p>
</template>
