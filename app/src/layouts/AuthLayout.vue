<script setup lang="ts">
import SuccessBar from "@/components/app/SuccessBar.vue";
</script>

<template>
  <div class="flex min-h-screen flex-col bg-background px-4">
    <!-- In the flow, so the bar moves the page down and covers nothing. -->
    <div class="sticky top-0 z-50 -mx-4 bg-background">
      <SuccessBar />
    </div>
    <div class="flex flex-1 items-center justify-center">
      <slot />
    </div>
  </div>
</template>
