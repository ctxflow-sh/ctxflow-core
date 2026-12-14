<script setup lang="ts">
/**
 * The data area of a view: marks it busy for assistive technology and, while a new answer is on
 * its way over data that is already shown, dims that data. Nothing is blocked: links and
 * controls keep working.
 */
defineProps<{
  /** The view is reading. */
  busy: boolean;
  /** Dim the data (a refetch over shown data, after the first wait). */
  dimmed: boolean;
}>();
</script>

<template>
  <div
    :aria-busy="busy"
    :class="[
      'transition-opacity duration-200 motion-reduce:transition-none',
      dimmed ? 'opacity-55 saturate-50' : undefined,
    ]"
    :data-busy="dimmed ? 'true' : undefined"
    data-testid="view-busy"
  >
    <slot />
  </div>
</template>
