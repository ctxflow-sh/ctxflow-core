<script setup lang="ts">
import CtxflowLogo from "./CtxflowLogo.vue";
import CtxflowWordmark from "./CtxflowWordmark.vue";

/** Horizontal lockup: mark + wordmark, sized off the wordmark height. */
withDefaults(defineProps<{ size?: number; animated?: boolean }>(), {
  size: 28,
  animated: false,
});
</script>

<template>
  <span class="inline-flex items-center" :style="{ gap: `${size * 0.45}px` }">
    <CtxflowLogo :size="size * 1.5" :animated="animated" />
    <CtxflowWordmark :size="size" />
  </span>
</template>
