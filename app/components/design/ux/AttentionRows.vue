<script setup lang="ts">
/**
 * B1 "Needs attention": at most 5 linked rows, red first, each one line: icon · subject · what
 * happened · count → the list or turn behind it. Empty: one green line.
 */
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
import { TONE_TEXT, type StateTone } from "@/design/ux-p1";
import type { AttentionItem } from "@/design/ux-p3";

const props = defineProps<{ items: AttentionItem[]; more: number }>();

interface Row {
  icon: Component;
  tone: StateTone;
  subject: string;
  /** True when the subject is code (a tool name): shown in mono. */
  code: boolean;
  what: string;
  count: string;
  to: RouteLocationRaw;
}

const plural = (n: number, one: string): string =>
  `${n} ${one}${n === 1 ? "" : "s"}`;

function rowOf(a: AttentionItem): Row {
  switch (a.kind) {
    case "failed_tool":
      return {
        icon: WrenchOff,
        tone: "failed",
        subject: a.tool,
        code: true,
        what: "failed",
        count: plural(a.calls, "call"),
        to: { path: "/design/ux-turn", query: { turn: "3", call: "32" } },
      };
    case "stale_document":
      return {
        icon: FileClock,
        tone: "attention",
        subject: a.documentRef,
        code: false,
        what:
          a.currentVersion === null
            ? `served ${a.servedVersion}, now deleted`
            : `served ${a.servedVersion}, now ${a.currentVersion}`,
        count: plural(a.turns, "turn"),
        to: {
          path: "/design/ux-conversations",
          query: { issue: "stale", document: a.documentRef },
        },
      };
    case "no_retrieval":
      return {
        icon: SearchX,
        tone: "attention",
        subject: a.agent.name ?? a.agent.serviceName,
        code: false,
        what: "answered without retrieval",
        count: plural(a.turns, "turn"),
        to: {
          path: "/design/ux-conversations",
          query: { issue: "missing-retrieval" },
        },
      };
    case "deleted_still_indexed":
      return {
        icon: Trash2,
        tone: "attention",
        subject: a.documentRef,
        code: false,
        what: "deleted, still indexed",
        count: plural(a.chunks, "chunk"),
        to: "/design/sources",
      };
    case "stopped_signal":
      return {
        icon: TriangleAlert,
        tone: "attention",
        subject: a.name,
        code: false,
        what: "stopped",
        count: `${a.daysAgo} d`,
        to: { path: "/design/ux-shell", query: { state: "stopped" } },
      };
  }
  return {
    icon: TriangleAlert,
    tone: "neutral",
    subject: "",
    code: false,
    what: "",
    count: "",
    to: "/design",
  };
}

const rows = computed(() => props.items.slice(0, 5).map(rowOf));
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
        >{{ items.length + more }}</span
      >
      <NuxtLink
        v-if="more > 0"
        to="/design/ux-conversations"
        class="ml-auto text-sm font-normal text-primary underline-offset-2 hover:underline"
        data-testid="attention-more"
        >+{{ more }} more</NuxtLink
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
        <NuxtLink
          :to="r.to"
          class="group grid grid-cols-[1rem_minmax(0,1fr)_auto_1rem] items-center gap-3 px-4 py-2.5 transition-colors hover:bg-accent/30 sm:px-5"
          :data-testid="`attention-row-${i}`"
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
        </NuxtLink>
      </li>
    </ul>
  </section>
</template>
