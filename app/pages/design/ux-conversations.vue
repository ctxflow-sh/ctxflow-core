<script setup lang="ts">
/**
 * Mockup (UX pass, phase 1, B2 + M4 + M6): Conversations with an Issues filter in `?issue=`,
 * rows people can read and issue icons. Every count of Usage and Documents lands here filtered.
 * The wrapper sets the proposed higher-contrast `--muted-foreground` (decision 3), mockup only.
 */
import {
  CalendarDays,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  X,
} from "@lucide/vue";
import type { LocationQuery } from "vue-router";
import ConversationList from "@/components/design/ux/ConversationList.vue";
import IssueFilter from "@/components/design/ux/IssueFilter.vue";
import MockupBar from "@/components/design/ux/MockupBar.vue";
import DesignNotes from "@/components/design/DesignNotes.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import {
  CONVERSATION_ROWS,
  DOCUMENTS_OF,
  ISSUES,
  UX_AGENTS,
  issueCountsOf,
  issueSlugOf,
} from "@/design/ux-p1";

useHead({ title: "Conversations · UX phase 1 · ctxflow" });

const route = useRoute();
const param = useQueryParam();
const issue = computed(() => issueSlugOf(param("issue")));
const user = computed(() => param("user"));
const agentId = computed(() => Number(param("agent")) || null);
const documentRef = computed(() => param("document"));

/** The list without the issue filter: what the chip counts are over. */
const base = computed(() =>
  CONVERSATION_ROWS.filter(
    (r) =>
      (user.value === "" || r.principalRef === user.value) &&
      (agentId.value === null || r.agent?.id === agentId.value) &&
      (documentRef.value === "" ||
        (DOCUMENTS_OF[r.id] ?? []).includes(documentRef.value)),
  ),
);
const counts = computed(() => issueCountsOf(base.value));
const rows = computed(() => {
  const spec = issue.value === null ? null : ISSUES[issue.value];
  return spec === null
    ? base.value
    : base.value.filter((r) => (r.omissionsByKind[spec.kind] ?? 0) > 0);
});

/** The query without one parameter (the removable chips). */
function without(...names: string[]): LocationQuery {
  return Object.fromEntries(
    Object.entries(route.query).filter(([k]) => !names.includes(k)),
  );
}

const agentName = computed(
  () => UX_AGENTS.find((a) => a.id === agentId.value)?.name ?? null,
);
const activeChips = computed(() =>
  [
    user.value === "" ? null : { key: "user", label: `User: ${user.value}` },
    agentName.value === null
      ? null
      : { key: "agent", label: `Agent: ${agentName.value}` },
    documentRef.value === ""
      ? null
      : { key: "document", label: `Document: ${documentRef.value}` },
  ].filter((c) => c !== null),
);

const STATES = computed(() => {
  const q = route.query;
  return [
    { label: "default", query: {} },
    { label: "stale", query: { issue: "stale" } },
    { label: "empty result", query: { issue: "failed-tool", user: "ana" } },
    { label: "from Documents", query: { document: "politicas/vacaciones" } },
    { label: "unused", query: { issue: "unused" } },
  ].map((s) => ({
    label: s.label,
    to: { query: s.query },
    current:
      JSON.stringify(Object.entries(s.query).sort()) ===
      JSON.stringify(Object.entries(q).sort()),
  }));
});
</script>

<template>
  <div
    class="mx-auto max-w-6xl pb-16 [--muted-foreground:#4b545d] dark:[--muted-foreground:#b4bac3]"
    data-proposed-token="muted-foreground"
  >
    <MockupBar :states="STATES" />

    <ViewHeader eyebrow="Observe · Production" title="Conversations" />

    <div class="mb-3 flex flex-col gap-3" data-testid="conversation-filters">
      <IssueFilter :active="issue" :counts="counts" :query="route.query" />
      <div class="flex flex-wrap items-center gap-2">
        <button
          v-for="f in ['User', 'Agent']"
          :key="f"
          type="button"
          class="inline-flex items-center gap-1 rounded-md border border-border px-2.5 py-1 text-sm text-muted-foreground hover:text-foreground"
        >
          {{ f }}<ChevronDown class="size-3.5" aria-hidden="true" />
        </button>
        <button
          type="button"
          class="inline-flex items-center gap-1.5 rounded-md border border-border px-2.5 py-1 text-sm text-muted-foreground hover:text-foreground"
        >
          <CalendarDays class="size-3.5" aria-hidden="true" />11–18 Nov
        </button>
        <NuxtLink
          v-for="c in activeChips"
          :key="c.key"
          :to="{ query: without(c.key) }"
          class="inline-flex max-w-full items-center gap-1 rounded-md bg-secondary px-2.5 py-1 text-sm"
          :aria-label="`Remove filter ${c.label}`"
          :data-testid="`filter-chip-${c.key}`"
        >
          <span class="truncate">{{ c.label }}</span><X
            class="size-3.5 shrink-0 text-muted-foreground"
            aria-hidden="true"
          />
        </NuxtLink>
      </div>
    </div>

    <ConversationList
      v-if="rows.length > 0"
      :rows="rows"
      :row-to="() => '/design/turn'"
      :show-unused="issue === 'unused'"
    />
    <div
      v-else
      class="flex flex-col items-center gap-2 rounded-lg border border-dashed border-border px-6 py-12 text-center"
      data-testid="conversations-no-match"
    >
      <p class="text-sm">
        No conversation
        {{
          issue === null
            ? "matches these filters"
            : `with ${ISSUES[issue].label.toLowerCase()} for these filters`
        }}.
      </p>
      <div class="flex flex-wrap justify-center gap-4 text-sm">
        <NuxtLink
          v-if="activeChips.length > 0 && issue !== null"
          :to="{ query: { issue } }"
          class="text-primary underline-offset-2 hover:underline"
          data-testid="no-match-widen"
          >Only {{ ISSUES[issue].label.toLowerCase() }}</NuxtLink
        >
        <NuxtLink
          :to="{ query: {} }"
          class="text-primary underline-offset-2 hover:underline"
          data-testid="no-match-clear"
          >Clear filters</NuxtLink
        >
      </div>
    </div>

    <footer
      class="mt-3 flex items-center justify-between gap-3 text-sm text-muted-foreground"
    >
      <span class="tabular-nums" data-testid="conversations-count"
        >{{ rows.length }} conversations</span
      >
      <span class="flex gap-1">
        <button
          type="button"
          disabled
          class="inline-flex size-8 items-center justify-center rounded-md border border-border opacity-50"
          aria-label="Newer"
        >
          <ChevronLeft class="size-4" aria-hidden="true" />
        </button>
        <button
          type="button"
          disabled
          class="inline-flex size-8 items-center justify-center rounded-md border border-border opacity-50"
          aria-label="Older"
        >
          <ChevronRight class="size-4" aria-hidden="true" />
        </button>
      </span>
    </footer>

    <DesignNotes
      title="Design notes · phase 1"
      class="mt-10"
      data-mockup-chrome
    >
      <h3>URL</h3>
      <ul>
        <li>
          <code>/projects/:p/environments/:e/conversations?issue=stale</code>.
          <code>issue</code> ∈
          <code>stale | missing-retrieval | failed-tool | unused</code>, single
          choice; unknown values are ignored. It combines with
          <code>user</code>, <code>agent</code>, <code>from</code>,
          <code>to</code>, <code>document</code>.
        </li>
        <li>
          Drill-down sources: Usage card and issue rows →
          <code>?issue=…</code>; Documents "Retrieved"/"Used" →
          <code>?document=&lt;ref&gt;</code> (and <code>&amp;issue=unused</code>
          for "not used").
        </li>
      </ul>
      <h3>API</h3>
      <ul>
        <li>
          <code>GET /api/environments/:id/conversations</code> gains
          <code>kind</code> (an <code>OmissionKind</code>, as on
          <code>/omissions</code>) and <code>document</code>.
        </li>
        <li>
          <code
            >ConversationSummary.omissionsByKind: Record&lt;OmissionKind, number
            | null&gt;</code
          >
          for the row icons.
        </li>
        <li>
          Chip counts: <code>GET …/conversations/issue-counts</code> with the
          list filters minus <code>kind</code>; conversations with ≥ 1 of each
          kind.
        </li>
      </ul>
      <h3>Rules</h3>
      <ul>
        <li>
          Default rows and badges show stale, missing retrieval and failed tool
          only. Unused context is grey, after a divider, and shows on rows only
          while its chip is on.
        </li>
        <li>
          The conversation id is behind the copy button (hover, focus); no mono
          text in the row.
        </li>
      </ul>
    </DesignNotes>
  </div>
</template>
