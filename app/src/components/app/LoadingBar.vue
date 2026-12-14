<script setup lang="ts">
import { useViewBusy } from "@/composables/useViewBusy";
/**
 * A thin bar on the lower edge of the context bar: the view on screen is reading data. It has no
 * value (the duration is unknown); with reduced motion it stands still.
 */
const busy = useViewBusy();
</script>

<template>
  <div
    v-if="busy !== null"
    class="pointer-events-none absolute inset-x-0 -bottom-px h-0.5 overflow-hidden bg-primary/15"
    role="progressbar"
    aria-label="Loading"
    data-testid="loading-bar"
  >
    <div
      class="loading-bar-run h-full w-1/3 bg-primary motion-reduce:w-full motion-reduce:animate-none motion-reduce:opacity-45"
    />
  </div>
</template>
