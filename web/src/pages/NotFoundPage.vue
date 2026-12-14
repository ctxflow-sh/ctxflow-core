<script setup lang="ts">
/** The route of every path that no other route matches. */
import ErrorPage from "@/components/app/ErrorPage.vue";
</script>

<template>
  <div data-testid="not-found-page">
    <ErrorPage :status-code="404" />
  </div>
</template>
