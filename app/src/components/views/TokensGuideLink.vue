<script setup lang="ts">
/** The link to the guide that says how to send the tokens of a model call. */
import { DOCS } from "#shared/docs";
</script>

<template>
  <a
    :href="DOCS.tokens"
    target="_blank"
    rel="noopener noreferrer"
    class="w-fit rounded-sm text-primary underline underline-offset-2 outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
    >How to send tokens</a
  >
</template>
