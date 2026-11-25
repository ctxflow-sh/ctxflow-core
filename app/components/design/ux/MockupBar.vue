<script setup lang="ts">
/** Mockup-only strip above a UX-pass page: back link and the states to review, kept out of word counts. */
import { ChevronLeft } from "@lucide/vue";
import type { RouteLocationRaw } from "vue-router";

withDefaults(
  defineProps<{
    states: readonly {
      label: string;
      to: RouteLocationRaw;
      current: boolean;
    }[];
    /** UX pass phase shown in the strip. */
    phase?: number;
  }>(),
  { phase: 1 },
);
</script>

<template>
  <div
    class="mb-6 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-dashed border-border bg-muted/40 px-3 py-2"
    data-mockup-chrome
    data-testid="mockup-bar"
  >
    <NuxtLink
      to="/design"
      class="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
      ><ChevronLeft class="size-3.5" aria-hidden="true" />Mockups</NuxtLink
    >
    <span
      class="font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
      >UX pass · phase {{ phase }}</span
    >
    <div class="flex flex-wrap gap-1">
      <NuxtLink
        v-for="s in states"
        :key="s.label"
        :to="s.to"
        :aria-current="s.current ? 'true' : undefined"
        :class="[
          'rounded-md px-2.5 py-1 font-mono text-xs transition-colors',
          s.current
            ? 'bg-primary text-primary-foreground'
            : 'text-muted-foreground hover:bg-accent hover:text-accent-foreground',
        ]"
        >{{ s.label }}</NuxtLink
      >
    </div>
    <slot />
  </div>
</template>
