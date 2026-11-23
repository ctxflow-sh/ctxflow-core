<script setup lang="ts">
/** Index of the customer guides. */
import { DOC_PAGES } from "#shared/docs";

definePageMeta({ layout: "docs" });
useHead({ title: "Guides · ctxflow" });
</script>

<template>
  <section class="flex flex-col gap-6" data-testid="docs-index">
    <div>
      <h1 class="text-2xl font-semibold tracking-[-0.02em]">Guides</h1>
      <p class="text-sm text-muted-foreground">
        From a new account to your first trace.
      </p>
    </div>
    <ul class="flex flex-col gap-3">
      <li
        v-for="page in DOC_PAGES"
        :key="page.slug"
        class="rounded-xl border border-border bg-card p-4"
      >
        <NuxtLink
          :to="`/docs/${page.slug}`"
          class="font-medium text-primary underline-offset-4 hover:underline"
          :data-testid="`docs-link-${page.slug}`"
          >{{ page.title }}</NuxtLink
        >
        <p class="mt-1 text-sm text-muted-foreground">{{ page.description }}</p>
      </li>
    </ul>
  </section>
</template>
