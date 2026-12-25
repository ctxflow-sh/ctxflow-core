<script setup lang="ts">
/** The route of every path that no other route matches. */
import ErrorPage from "@/components/app/ErrorPage.vue";
</script>

<template>
  <div data-testid="not-found-page" class="flex flex-col self-stretch">
    <ErrorPage :status-code="404" />
  </div>
</template>
