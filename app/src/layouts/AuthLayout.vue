<script setup lang="ts">
import SuccessBar from "@/components/app/SuccessBar.vue";
</script>

<template>
  <div class="flex min-h-screen items-center justify-center bg-background px-4">
    <div class="fixed inset-x-0 top-0 z-50 bg-background">
      <SuccessBar />
    </div>
    <slot />
  </div>
</template>
