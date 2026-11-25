<script setup lang="ts">
/** Index of the design mockups of the data views (M08 T2). */
import { ArrowUpRight } from "@lucide/vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import StateSwitcher from "@/components/design/StateSwitcher.vue";

useHead({ title: "Design mockups · ctxflow" });
const { state, to } = useDesignState();

const PAGES = [
  {
    path: "/design/ux-health",
    title: "UX pass 3 · Health",
    note: "Environment landing: 4 state tiles with drill-down, secondary row, Needs attention (max 5), folded Not measured. Issues, healthy, waiting, rejected, silent, partial.",
  },
  {
    path: "/design/ux-shell",
    title: "UX pass 3 · Shell",
    note: "New IA sidebar, project and environment switcher with status, context bar with the ingest status line, mobile sheet; shown on Data received.",
  },
  {
    path: "/design/ux-keys",
    title: "UX pass 3 · Keys",
    note: "Keys in the environment with Rotate (new, copy once, revoke now or later), project page as environments with status, first run in two screens.",
  },
  {
    path: "/design/ux-turn",
    title: "UX pass 2 · Turn",
    note: "One row per chunk and per tool call, detail in expandable rows, no omission column, one-line summary, conversation header and turn tabs with state dots.",
  },
  {
    path: "/design/ux-conversations",
    title: "UX pass 1 · Conversations",
    note: "Issues filter in ?issue= (stale, missing retrieval, failed tool, unused), readable rows with issue icons, empty result, drill-down from Documents.",
  },
  {
    path: "/design/ux-usage",
    title: "UX pass 1 · Usage",
    note: "M13 card pattern: stale context first, trust figures behind (i), issues as linked rows, no codes on labels.",
  },
  {
    path: "/design/conversations",
    title: "Conversations",
    note: "List with filters (end user, agent, dates), keyset pagination and per-row facts: turns, tools, failures, omissions.",
  },
  {
    path: "/design/turn",
    title: "Turn timeline",
    note: "Ordered steps: retrieval with chunks (score, source, version, usage), tool calls (status, remote or local), the answer, and the omissions with their evidence.",
  },
  {
    path: "/design/actions",
    title: "Actions per user",
    note: "Tool calls by end user with status, conversation and turn, and aggregate counts on top.",
  },
  {
    path: "/design/catalog",
    title: "Consulted catalog",
    note: "Documents and chunks with retrieved, assessed and used counts, plus the unknown-source bucket.",
  },
  {
    path: "/design/usage",
    title: "Usage overview",
    note: "M3, M4, M5 and M8 as numerator, denominator and ratio; omissions by kind.",
  },
  {
    path: "/design/lineage",
    title: "Lineage and staleness",
    note: "M12: the source state of each chunk in the turn (current, stale, ambiguous, unknown, with reason and evidence), the C6 card, and stale_context in the omission lists.",
  },
  {
    path: "/design/adapters",
    title: "Adapters",
    note: "R4: list, draft editor with 422 errors per path, review and publish with diff, versions, no-key and denied states, worker setup.",
  },
  {
    path: "/design/stale-now",
    title: "Stale chunk, current version",
    note: "R4: next to a stale mark, the version and hash that the source has now, or that it was deleted.",
  },
  {
    path: "/design/signals-na",
    title: "Signals that do not apply",
    note: "R4: not-available items that share one missing signal collapse into one quiet line, in usage, omissions and the turn.",
  },
  {
    path: "/design/index-health",
    title: "Index health",
    note: "M13: source coverage per index, ID stability by id_mode, adds and deletes per day, lag source to index. Partial, n/a and empty states.",
  },
  {
    path: "/design/sources",
    title: "Sources",
    note: "M13: per source, the last version, when it changed, whether the index has it, and the deleted-in-source flag.",
  },
  {
    path: "/design/never-retrieved",
    title: "Never retrieved",
    note: "M13: tab of Catalog. Documents and chunks of the index that no agent retrieved, with the match-rate guard.",
  },
  {
    path: "/design/signals",
    title: "Signals",
    note: "M13: S1 to S11 with first and last seen, coverage, what each signal unlocks, stopped and not-collected states.",
  },
  {
    path: "/design/states",
    title: "Partial states",
    note: "Every not-available banner, the empty-project instructions and the waiting-for-first-data state, side by side.",
  },
] as const;
</script>

<template>
  <div class="mx-auto max-w-4xl">
    <ViewHeader
      eyebrow="M08 · design"
      title="Design mockups"
      description="Static mockups of the data views with sample data of a RAG support agent. Each page has a state switch: full, unavailable, empty, waiting."
    />
    <StateSwitcher :state="state" />
    <ul class="grid gap-4 sm:grid-cols-2" data-testid="design-index">
      <li v-for="p in PAGES" :key="p.path">
        <NuxtLink
          :to="to(p.path)"
          class="group flex h-full flex-col gap-2 rounded-lg border border-border bg-card p-5 transition-colors hover:border-primary/50 hover:bg-accent/40"
          :data-testid="`design-link-${p.path.split('/').pop()}`"
        >
          <span class="flex items-center justify-between">
            <span class="font-medium">{{ p.title }}</span>
            <ArrowUpRight
              class="size-4 text-muted-foreground transition-transform group-hover:-translate-y-0.5 group-hover:translate-x-0.5"
            />
          </span>
          <span class="text-sm text-muted-foreground">{{ p.note }}</span>
          <code class="mt-auto pt-2 font-mono text-xs text-muted-foreground">{{
            p.path
          }}</code>
        </NuxtLink>
      </li>
    </ul>
  </div>
</template>
