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
    <div class="flex flex-col gap-2 text-[13px]">
      <p>
        <strong>Index</strong> (<code>index</code>),
        <strong>Sources</strong> (<code>sources</code>) and
        <strong>Signals</strong> (<code>signals</code>) are new entries of
        <code>ENVIRONMENT_NAV</code>. Index and Sources sit next to Usage
        because they answer the same kind of question ("how healthy is it?");
        Signals sits last of the views, right before Adapters, because it
        explains what the rest needs.
      </p>
      <p>
        <strong>Never retrieved</strong> is not an entry: it is a tab of Catalog
        ("Consulted" | "Never retrieved"), the complement of the same document
        and chunk lists.
      </p>
    </div>
  </div>
</template>
