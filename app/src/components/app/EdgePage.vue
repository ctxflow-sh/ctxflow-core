<script setup lang="ts">
/**
 * Root of a page that runs edge to edge in the shell: no page padding, a column that fills the free
 * height and, from `lg`, owns its scroll. Below `lg` the page scrolls with the window.
 * `workspace` is for pages whose panels scroll inside: the root itself never scrolls from `lg`.
 * Without it the root scrolls (document-like pages).
 */
defineProps<{ workspace?: boolean }>();
</script>

<template>
  <div
    data-page-edge
    class="flex min-h-0 flex-1 flex-col"
    :class="workspace ? 'lg:overflow-hidden' : 'lg:overflow-auto'"
  >
    <slot />
  </div>
</template>
