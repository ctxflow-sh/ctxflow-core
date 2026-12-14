<script setup lang="ts">
/**
 * B1 "Needs attention": at most 5 linked rows, red first, each one line: icon · subject · what
 * happened · count → the list or turn behind it. Empty: one green line.
 */
import { RouterLink } from "vue-router";
import { computed } from "vue";
import type { Component } from "vue";
import type { RouteLocationRaw } from "vue-router";
import {
  ChevronRight,
  CircleCheck,
  FileClock,
  SearchX,
  Trash2,
  TriangleAlert,
  WrenchOff,
} from "@lucide/vue";
import type { AttentionItem } from "#shared/health";
import { documentName } from "@/lib/format";
import { toolLabel } from "@/lib/turn-view";
import { UNNAMED_TOOL } from "#shared/agent-read";
import { TONE_TEXT, type StateTone } from "@/lib/state-tone";

const props = defineProps<{
  items: AttentionItem[];
  more: number;
  /** Path of a view of the environment (`segment` empty for Health). */
  pathOf: (segment: string) => string;
  /** The range of the page, kept on the drill-down links. */
  range: { from: string; to: string };
}>();

interface Row {
  icon: Component;
  tone: StateTone;
  subject: string;
  /** True when the subject is code (a tool name or a derived document name): shown in mono. */
  code: boolean;
  /** Tooltip: the `source_id` behind a document title. */
  hint?: string;
  what: string;
  count: string;
  to: RouteLocationRaw;
}

const plural = (n: number, one: string): string =>
  `${n} ${one}${n === 1 ? "" : "s"}`;

function conversations(query: Record<string, string>): RouteLocationRaw {
  return {
    path: props.pathOf("conversations"),
    query: { ...props.range, ...query },
  };
}

/** True when the document row shows its `source_id` (no declared title). */
function isDerived(a: { documentRef: string; sourceTitle: string | null }) {
  return documentName(a.sourceTitle, a.documentRef).origin === "derived";
}

function rowOf(a: AttentionItem): Row {
  switch (a.kind) {
    case "failed_tool":
      return {
        icon: WrenchOff,
        tone: "failed",
        subject: toolLabel(a.tool),
        code: a.tool !== UNNAMED_TOOL,
        what: "failed",
        count: plural(a.calls, "call"),
        to: props.pathOf(`turns/${a.turnRef}`),
      };
    case "stale_document":
      return {
        icon: FileClock,
        tone: "attention",
        subject: documentName(a.sourceTitle, a.documentRef).label,
        code: isDerived(a),
        hint: a.documentRef,
        what: a.deleted ? "served deleted content" : "served an older version",
        count: plural(a.turns, "turn"),
        to: conversations({ issue: "stale", document: a.documentRef }),
      };
    case "no_retrieval":
      return {
        icon: SearchX,
        tone: "attention",
        subject: a.agent.name ?? a.agent.serviceName,
        code: false,
        what: "answered without retrieval",
        count: plural(a.turns, "turn"),
        to: conversations({
          issue: "missing-retrieval",
          agent: a.agent.id,
        }),
      };
    case "deleted_still_indexed":
      return {
        icon: Trash2,
        tone: "attention",
        subject: documentName(a.sourceTitle, a.documentRef).label,
        code: isDerived(a),
        hint: a.documentRef,
        what: "deleted, still indexed",
        count: plural(a.chunks, "chunk"),
        to: props.pathOf("sources"),
      };
    case "stopped_signal":
      return {
        icon: TriangleAlert,
        tone: "attention",
        subject: a.name,
        code: false,
        what: "stopped",
        count: `${a.daysAgo} d`,
        to: props.pathOf("data-received"),
      };
  }
}

const rows = computed(() => props.items.map(rowOf));
</script>

<template>
  <section
    class="rounded-lg border border-border bg-card"
    aria-labelledby="attention-title"
    data-testid="needs-attention"
  >
    <h2
      id="attention-title"
      class="flex items-baseline gap-2 px-4 pt-4 pb-2 text-sm font-medium sm:px-5"
    >
      Needs attention
      <span
        v-if="items.length > 0"
        class="text-muted-foreground tabular-nums"
        data-testid="attention-count"
        >{{ items.length + more }}</span
      >
      <RouterLink
        v-if="more > 0"
        :to="{ path: pathOf('conversations'), query: range }"
        class="ml-auto text-sm font-normal text-primary underline-offset-2 hover:underline"
        data-testid="attention-more"
        >+{{ more }} more</RouterLink
      >
    </h2>
    <p
      v-if="rows.length === 0"
      class="flex items-center gap-2 px-4 pb-4 text-sm text-success sm:px-5"
      data-testid="attention-none"
    >
      <CircleCheck class="size-4" aria-hidden="true" />Nothing right now
    </p>
    <ul v-else class="pb-1.5">
      <li v-for="(r, i) in rows" :key="i">
        <RouterLink
          :to="r.to"
          class="group grid grid-cols-[1rem_minmax(0,1fr)_auto_1rem] items-center gap-3 px-4 py-2.5 transition-colors hover:bg-accent/30 sm:px-5"
          :data-testid="`attention-row-${i}`"
          :data-kind="items[i]?.kind"
          :data-tone="r.tone"
        >
          <component
            :is="r.icon"
            :class="['size-4', TONE_TEXT[r.tone]]"
            aria-hidden="true"
          />
          <span class="flex min-w-0 flex-col text-sm sm:block sm:truncate">
            <span
              :class="[
                'truncate font-medium',
                r.code && 'font-mono text-[13px]',
              ]"
              :title="r.hint"
              >{{ r.subject }}</span
            >
            <span class="truncate text-muted-foreground sm:ml-1.5">{{
              r.what
            }}</span>
          </span>
          <span
            :class="['text-sm font-medium tabular-nums', TONE_TEXT[r.tone]]"
            >{{ r.count }}</span
          >
          <ChevronRight
            class="size-4 text-muted-foreground transition-transform group-hover:translate-x-0.5 group-hover:text-primary"
            aria-hidden="true"
          />
        </RouterLink>
      </li>
    </ul>
  </section>
</template>
