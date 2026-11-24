<script setup lang="ts">
/** Mockup-only: the environment navigation as proposed (M13 proposal 16), new entries marked. */
import { Activity, Radio, RefreshCw } from "@lucide/vue";
import type { Component } from "vue";
import { ENVIRONMENT_NAV } from "@/lib/nav";

interface Entry {
  segment: string;
  label: string;
  icon: Component;
  isNew: boolean;
}

const existing: Entry[] = ENVIRONMENT_NAV.map((n) => ({ ...n, isNew: false }));
const at = (list: Entry[], segment: string): number =>
  list.findIndex((e) => e.segment === segment);
const entries: Entry[] = [...existing];
entries.splice(
  at(existing, "usage") + 1,
  0,
  { segment: "index", label: "Index", icon: Activity, isNew: true },
  { segment: "sources", label: "Sources", icon: RefreshCw, isNew: true },
);
entries.splice(at(entries, "adapters"), 0, {
  segment: "signals",
  label: "Signals",
  icon: Radio,
  isNew: true,
});
</script>

<template>
  <div class="grid gap-4 sm:grid-cols-[14rem_minmax(0,1fr)]">
    <ul
      class="flex flex-col gap-0.5 rounded-md border border-border bg-card p-1.5"
      data-testid="nav-proposal"
    >
      <li
        v-for="e in entries"
        :key="e.segment"
        :class="[
          'flex items-center gap-2 rounded px-2 py-1.5 text-sm',
          e.isNew
            ? 'bg-accent text-accent-foreground'
            : 'text-muted-foreground',
        ]"
        :data-testid="`nav-entry-${e.segment}`"
        :data-new="e.isNew"
      >
        <component :is="e.icon" class="size-4" aria-hidden="true" />
        {{ e.label }}
        <span
          v-if="e.isNew"
          class="ml-auto font-mono text-[10px] tracking-wider uppercase"
          >new</span
        >
      </li>
    </ul>
    <ul class="flex flex-col gap-1 text-[13px]">
      <li class="ml-4 list-disc">
        <strong>Index</strong>, <strong>Sources</strong>: after Usage.
      </li>
      <li class="ml-4 list-disc"><strong>Signals</strong>: before Adapters.</li>
      <li class="ml-4 list-disc">
        <strong>Never retrieved</strong>: a tab of Catalog, not an entry.
      </li>
    </ul>
  </div>
</template>
