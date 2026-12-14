<script setup lang="ts">
/** Wordmark "ctxflow.sh": the x is tinted to bridge into the mark. */
withDefaults(defineProps<{ size?: number }>(), { size: 24 });
</script>

<template>
  <span
    class="font-sans leading-none font-semibold tracking-[-0.03em] text-foreground"
    :style="{ fontSize: `${size}px` }"
  >
    ct<span class="text-brand-aqua">x</span>flow<span
      class="font-normal text-muted-foreground"
      >.sh</span
    >
  </span>
</template>
