<script setup lang="ts">
/** The two tabs of Catalog: what the agent consulted, and what the index holds that nobody does. */
import { CATALOG_TABS, type CatalogTab } from "@/lib/catalog-tabs";

defineProps<{
  /** The open tab. */
  current: CatalogTab;
  /** Query of the page (the `?from=&to=` range) kept when the tab changes. */
  query?: Record<string, unknown>;
}>();
</script>

<template>
  <nav class="flex gap-1.5" data-testid="catalog-tabs" aria-label="Documents">
    <NuxtLink
      v-for="t in CATALOG_TABS"
      :key="t.id"
      :to="{
        query: { ...query, tab: t.id === 'consulted' ? undefined : t.id },
      }"
      :class="[
        'rounded-md border px-2.5 py-1 font-mono text-xs',
        current === t.id
          ? 'border-primary bg-accent text-accent-foreground'
          : 'border-border text-muted-foreground hover:text-foreground',
      ]"
      :aria-current="current === t.id ? 'page' : undefined"
      :data-testid="`tab-${t.id}`"
      >{{ t.label }}</NuxtLink
    >
  </nav>
</template>
