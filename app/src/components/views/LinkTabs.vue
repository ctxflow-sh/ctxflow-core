<script setup lang="ts">
/** A row of pill links where one is current; each link's route is given by the caller. */
import { RouterLink } from "vue-router";
import type { RouteLocationRaw } from "vue-router";
import type { TabsVariant } from "@/components/ui/tabs/context";

withDefaults(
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
    /** `default` (pill) or `underline`, the look of the dock tabs. */
    variant?: TabsVariant;
  }>(),
  { variant: "default" },
);
</script>

<template>
  <nav
    :class="variant === 'underline' ? 'flex gap-1' : 'flex gap-1.5'"
    :aria-label="label"
    :data-testid="testid"
  >
    <RouterLink
      v-for="t in tabs"
      :key="t.id"
      :to="t.to"
      :class="
        variant === 'underline'
          ? [
              'relative inline-flex h-9 items-center rounded-md px-2.5 text-[13px] font-medium whitespace-nowrap outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 after:absolute after:inset-x-2 after:-bottom-0.5 after:h-0.5 after:rounded-full after:bg-primary',
              current === t.id
                ? 'text-foreground after:opacity-100'
                : 'text-muted-foreground after:opacity-0 hover:text-foreground',
            ]
          : [
              'rounded-md border px-2.5 py-1 font-mono text-xs',
              current === t.id
                ? 'border-primary bg-accent text-accent-foreground'
                : 'border-border text-muted-foreground hover:text-foreground',
            ]
      "
      :aria-current="current === t.id ? 'page' : undefined"
      :data-testid="`${itemTestid}${t.id}`"
      >{{ t.label }}</RouterLink
    >
  </nav>
</template>
