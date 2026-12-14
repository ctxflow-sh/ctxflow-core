<script setup lang="ts">
/** The environment never sent a pipeline step, so there is no chain to show; says how to get one. */
import { DOCS } from "#shared/docs";
import PlainUnavailable from "@/components/views/PlainUnavailable.vue";

defineProps<{ testid: string }>();
</script>

<template>
  <PlainUnavailable :testid="testid">
    Pipelines are not instrumented here. Instrument the pipeline to see the
    chain.
    <a
      :href="DOCS.ingestion"
      class="text-primary underline-offset-2 hover:underline"
      target="_blank"
      rel="noopener noreferrer"
      >How to instrument</a
    >
  </PlainUnavailable>
</template>
