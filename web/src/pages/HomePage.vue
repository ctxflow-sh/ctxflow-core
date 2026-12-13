<script setup lang="ts">
import { useQuery } from "@tanstack/vue-query";
import { errorMessage } from "../lib/errors";
import { orpc } from "../lib/orpc";

const health = useQuery(orpc.instance.health.get.queryOptions());
</script>

<template>
  <main data-testid="home-page">
    ctxflow
    <p v-if="health.isPending.value" data-testid="health-status">checking</p>
    <p v-else-if="health.error.value" data-testid="health-status">
      {{ errorMessage(health.error.value, "Health check failed") }}
    </p>
    <p v-else data-testid="health-status">{{ health.data.value?.status }}</p>
  </main>
</template>
