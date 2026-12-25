<script setup lang="ts">
/**
 * The place of a value that is not here yet. It takes the height of the text around it, shows only after a
 * short wait (a quick read flashes nothing) and does not move with reduced motion.
 */
import { useAfterDelay } from "@/composables/useAfterDelay";

const late = useAfterDelay(true);
</script>

<template>
  <span class="relative inline-block max-w-full align-top">
    &#8203;
    <span
      class="absolute inset-x-0 inset-y-[0.15lh] animate-pulse rounded-sm bg-primary/15 motion-reduce:animate-none"
      :class="!late && 'invisible'"
      aria-hidden="true"
    />
    <slot />
  </span>
</template>
