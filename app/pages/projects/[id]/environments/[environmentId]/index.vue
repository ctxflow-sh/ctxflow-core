<script setup lang="ts">
/**
 * Root of an environment. Health lands here in phase 3b; until then the root opens Conversations,
 * the view that used to be the first one.
 */
const route = useRoute();
await navigateTo(
  {
    path: `${route.path.replace(/\/$/, "")}/conversations`,
    query: route.query,
  },
  { replace: true },
);
</script>

<template>
  <div />
</template>
