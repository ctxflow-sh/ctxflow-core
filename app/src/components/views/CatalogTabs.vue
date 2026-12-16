<script setup lang="ts">
/** The two tabs of Catalog: what the agent consulted, and what the index holds that nobody does. */

import { computed } from "vue";
import LinkTabs from "@/components/views/LinkTabs.vue";
import { CATALOG_TABS, type CatalogTab } from "@/lib/catalog-tabs";

const props = defineProps<{
  /** The open tab. */
  current: CatalogTab;
  /** Query of the page (the range) kept when the tab changes. */
  query?: Record<string, unknown>;
}>();

const tabs = computed(() =>
  CATALOG_TABS.map((t) => ({
    ...t,
    to: {
      query: { ...props.query, tab: t.id === "consulted" ? undefined : t.id },
    },
  })),
);
</script>

<template>
  <LinkTabs
    variant="underline"
    :tabs="tabs"
    :current="current"
    label="Documents"
    testid="catalog-tabs"
    item-testid="tab-"
  />
</template>
