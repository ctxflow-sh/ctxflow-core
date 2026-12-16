<script setup lang="ts">
/** One line of description under a title, edge to edge, closed by a bottom border. */
withDefaults(defineProps<{ size?: "xs" | "sm" }>(), { size: "sm" });
</script>

<template>
  <p
    class="shrink-0 border-b border-border px-3.5 py-2 text-muted-foreground"
    :class="size === 'xs' ? 'text-xs' : 'text-sm'"
  >
    <slot />
  </p>
</template>
