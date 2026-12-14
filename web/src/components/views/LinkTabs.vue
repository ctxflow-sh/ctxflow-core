<script setup lang="ts">
/** A row of pill links where one is current; each link's route is given by the caller. */

import { RouterLink } from "vue-router";
import type { RouteLocationRaw } from "vue-router";

defineProps<{
  tabs: ReadonlyArray<{ id: string; label: string; to: RouteLocationRaw }>;
  /** Id of the current tab. */
  current: string;
  /** Accessible name of the nav. */
  label: string;
  /** `data-testid` of the nav. */
  testid: string;
  /** Prefix of each link's `data-testid`; the tab id follows. */
  itemTestid: string;
}>();
</script>

<template>
  <nav class="flex gap-1.5" :aria-label="label" :data-testid="testid">
    <RouterLink
      v-for="t in tabs"
      :key="t.id"
      :to="t.to"
      :class="[
        'rounded-md border px-2.5 py-1 font-mono text-xs',
        current === t.id
          ? 'border-primary bg-accent text-accent-foreground'
          : 'border-border text-muted-foreground hover:text-foreground',
      ]"
      :aria-current="current === t.id ? 'page' : undefined"
      :data-testid="`${itemTestid}${t.id}`"
      >{{ t.label }}</RouterLink
    >
  </nav>
</template>
