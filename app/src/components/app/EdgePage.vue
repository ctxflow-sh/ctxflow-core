<script setup lang="ts">
/**
 * Root of a page that runs edge to edge in the shell: no page padding, a column that fills the free
 * height and, from `lg`, scrolls on its own. Below `lg` the page scrolls with the window.
 */
</script>

<template>
  <div data-page-edge class="flex min-h-0 flex-1 flex-col lg:overflow-auto">
    <slot />
  </div>
</template>
