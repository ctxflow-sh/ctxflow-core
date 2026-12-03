<script setup lang="ts">
/** P8: the environment never sent a pipeline step, so there is no chain to show; says how to get one. */
import { PlugZap } from "@lucide/vue";
import { DOCS } from "#shared/docs";

defineProps<{ testid: string }>();
</script>

<template>
  <p
    class="flex items-center gap-2 rounded-lg border border-dashed border-warning/50 bg-warning/5 px-4 py-3 text-sm"
    :data-testid="testid"
  >
    <PlugZap class="size-4 shrink-0 text-warning" aria-hidden="true" />
    <span
      >Pipelines are not instrumented here. Instrument the pipeline to see the
      chain.
      <a
        :href="DOCS.ingestion"
        class="text-primary underline-offset-2 hover:underline"
        target="_blank"
        rel="noopener"
        >How to instrument</a
      ></span
    >
  </p>
</template>
