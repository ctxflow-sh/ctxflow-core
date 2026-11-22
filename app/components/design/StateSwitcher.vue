<script setup lang="ts">
/** Mockup-only control: switches the scenario of the page through `?state=`. */
import { DESIGN_STATES, type DesignState } from "@/design/fixtures";

defineProps<{ state: DesignState }>();

const HINTS: Record<DesignState, string> = {
  full: "Every signal present",
  unavailable: "Only agent spans (S1)",
  empty: "No API key traffic yet",
  waiting: "Key created, no spans yet",
};
</script>

<template>
  <div
    class="mb-6 flex flex-wrap items-center gap-3 rounded-lg border border-dashed border-border bg-muted/40 px-3 py-2"
    data-testid="state-switcher"
  >
    <span
      class="font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
      >Mockup state</span
    >
    <div class="flex flex-wrap gap-1">
      <NuxtLink
        v-for="s in DESIGN_STATES"
        :key="s"
        :to="{ query: s === 'full' ? {} : { state: s } }"
        :data-testid="`state-switch-${s}`"
        :aria-current="s === state ? 'true' : undefined"
        :class="[
          'rounded-md px-2.5 py-1 font-mono text-xs transition-colors',
          s === state
            ? 'bg-primary text-primary-foreground'
            : 'text-muted-foreground hover:bg-accent hover:text-accent-foreground',
        ]"
        >{{ s }}</NuxtLink
      >
    </div>
    <span class="text-xs text-muted-foreground">{{ HINTS[state] }}</span>
  </div>
</template>
