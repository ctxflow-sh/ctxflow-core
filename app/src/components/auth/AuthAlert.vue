<script setup lang="ts">
/** The error banner of the auth cards. The caller sets the test id and `data-error-code`. */
</script>

<template>
  <div
    role="alert"
    class="mb-6 rounded-lg border border-destructive/30 bg-destructive/10 px-4 py-3 text-sm text-destructive"
  >
    <slot />
  </div>
</template>
