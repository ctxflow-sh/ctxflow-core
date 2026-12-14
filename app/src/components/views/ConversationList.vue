<script setup lang="ts">
/**
 * Conversations as rows people can read: the name (`displayName`) is the row link; user and agent
 * are secondary text, then time, turns and issue icons. The id is behind a copy button only, never
 * the name. A table on desktop, a card per conversation on mobile.
 */
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { RouterLink } from "vue-router";
import { Check, Copy } from "@lucide/vue";
import { useClipboard } from "@vueuse/core";
import type { RouteLocationRaw } from "vue-router";
import IssueIcons from "@/components/views/IssueIcons.vue";
import type { ConversationSummary } from "#shared/agent-read";
import { formatDateTime } from "@/lib/format";
import { displayName } from "#shared/display-name";

defineProps<{
  rows: ConversationSummary[];
  rowTo: (row: ConversationSummary) => RouteLocationRaw;
}>();

const pathOf = useEnvPathOf();
const { copy, copied, text } = useClipboard({ copiedDuring: 1500 });
const agentName = (r: ConversationSummary): string =>
  r.agent?.name ?? r.agent?.serviceName ?? "Unknown agent";
/** The fallback "Conversation · date": no declared title and nothing the conversation was about. */
const isFallback = (r: ConversationSummary): boolean =>
  nameOf(r).origin === "derived" &&
  r.topics.documents.length === 0 &&
  r.topics.tools.length === 0;
const nameOf = (r: ConversationSummary) =>
  displayName({
    kind: "conversation",
    sdkTitle: r.title,
    topics: r.topics,
    startedAt: r.firstSeen,
  });
</script>

<template>
  <div
    class="overflow-hidden rounded-lg border border-border bg-card"
    role="table"
    aria-label="Conversations"
    data-testid="conversation-list"
  >
    <div
      role="row"
      class="hidden grid-cols-[minmax(0,1fr)_9rem_4rem_minmax(0,1.3fr)_2.5rem] gap-4 border-b border-border px-4 py-2.5 text-xs font-medium text-muted-foreground md:grid"
    >
      <span role="columnheader">Conversation</span
      ><span role="columnheader">Last activity</span
      ><span role="columnheader" class="text-right">Turns</span
      ><span role="columnheader">Issues</span
      ><span role="columnheader"><span class="sr-only">Actions</span></span>
    </div>
    <div role="rowgroup" class="divide-y divide-border">
      <div
        v-for="r in rows"
        :key="r.id"
        role="row"
        class="group relative grid grid-cols-[minmax(0,1fr)_auto] gap-x-3 gap-y-1.5 px-4 py-3 transition-colors md:py-2 hover:bg-accent/30 md:grid-cols-[minmax(0,1fr)_9rem_4rem_minmax(0,1.3fr)_2.5rem] md:items-center md:gap-4"
        data-testid="conversation-row"
        :data-conversation-ref="r.ref"
      >
        <div role="cell" class="flex min-w-0 flex-col">
          <RouterLink
            :to="rowTo(r)"
            class="line-clamp-2 font-medium break-words outline-none after:absolute after:inset-0 focus-visible:underline"
            :class="isFallback(r) ? 'text-muted-foreground' : ''"
            data-testid="conversation-link"
          >
            <span
              data-testid="conversation-name"
              :data-origin="nameOf(r).origin"
              >{{ nameOf(r).label }}</span
            >
          </RouterLink>
          <span
            class="truncate text-sm text-muted-foreground"
            data-testid="conversation-secondary"
          >
            <RouterLink
              v-if="r.principalRef !== null"
              :to="{ path: pathOf('tools'), query: { user: r.principalRef } }"
              class="relative z-10 hover:text-foreground hover:underline"
              data-testid="conversation-user-link"
              >{{ r.principalRef }}</RouterLink><span v-else class="italic"
              >No user</span
            >
            · {{ agentName(r)
            }}<span class="md:hidden"> · {{ r.turnCount }} turns</span>
          </span>
        </div>
        <span
          role="cell"
          class="text-right text-sm text-muted-foreground tabular-nums md:text-left"
          >{{ formatDateTime(r.lastSeen) }}</span
        >
        <span
          role="cell"
          class="hidden text-right text-sm tabular-nums md:block"
          >{{ r.turnCount }}<span class="sr-only"> turns</span></span
        >
        <div role="cell" class="col-span-2 md:col-span-1">
          <IssueIcons :counts="r.omissionsByKind" />
        </div>
        <div role="cell" class="col-span-2 md:col-span-1">
          <button
            type="button"
            class="relative z-10 inline-flex h-8 w-fit items-center gap-1.5 rounded-md text-xs text-muted-foreground hover:text-foreground focus-visible:opacity-100 md:size-8 md:justify-center md:opacity-0 md:transition-opacity md:group-hover:opacity-100 md:hover:bg-accent"
            :aria-label="`Copy conversation id ${r.key}`"
            :title="r.key"
            data-testid="copy-conversation-id"
            @click="copy(r.key)"
          >
            <Check
              v-if="copied && text === r.key"
              class="size-4 text-success"
              aria-hidden="true"
            />
            <Copy v-else class="size-4" aria-hidden="true" />
            <span class="md:hidden">Copy ID</span>
          </button>
        </div>
      </div>
    </div>
  </div>
</template>
