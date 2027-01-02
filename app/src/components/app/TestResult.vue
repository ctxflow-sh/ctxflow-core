<script setup lang="ts">
/** The outcome of a test under its row. The live region stays in the page while there is none, so it is announced. */
defineProps<{ result: { ok: boolean; text: string } | null }>();
</script>

<template>
  <p
    role="status"
    :class="[
      'text-[13px]',
      result?.ok ? 'text-success' : 'text-destructive',
      result === null && 'sr-only',
    ]"
    :data-ok="result?.ok"
  >
    {{ result?.text }}
  </p>
</template>
