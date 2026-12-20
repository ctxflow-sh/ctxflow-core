<script setup lang="ts">
/** A row of underline tabs where one is current; each link's route is given by the caller. */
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
  <nav class="flex gap-1" :aria-label="label" :data-testid="testid">
    <RouterLink
      v-for="t in tabs"
      :key="t.id"
      :to="t.to"
      :class="[
        'relative inline-flex h-9 items-center rounded-md px-2.5 text-[13px] font-medium whitespace-nowrap outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 after:absolute after:inset-x-2 after:-bottom-0.5 after:h-0.5 after:rounded-full after:bg-primary',
        current === t.id
          ? 'text-foreground after:opacity-100'
          : 'text-muted-foreground after:opacity-0 hover:text-foreground',
      ]"
      :aria-current="current === t.id ? 'page' : undefined"
      :data-testid="`${itemTestid}${t.id}`"
      >{{ t.label }}</RouterLink
    >
  </nav>
</template>
