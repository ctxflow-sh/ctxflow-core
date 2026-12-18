<script setup lang="ts">
/**
 * Conversations as dense rows people can read: the name (`displayName`) is the row link; user and
 * agent, time, turns and issue icons follow. The id is behind a copy button only, never the name. A
 * table from `md`, a card per conversation below.
 */
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { RouterLink } from "vue-router";
import { Check, Copy } from "@lucide/vue";
import { useClipboard } from "@vueuse/core";
import type { RouteLocationRaw } from "vue-router";
import IssueIcons from "@/components/views/IssueIcons.vue";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import { formatDateTime, plural } from "@/lib/format";
import { displayName } from "#shared/display-name";
import type { AnalyticsConversationSummaryBody as ConversationSummary } from "@/generated/api/types.gen";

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
  <Table
    size="dense"
    :class="CARD_TABLE"
    aria-label="Conversations"
    data-testid="conversation-list"
  >
    <TableHeader :class="CARD_HEAD">
      <TableRow>
        <TableHead class="w-[44%]">Conversation</TableHead>
        <TableHead>User · agent</TableHead>
        <TableHead>Last activity</TableHead>
        <TableHead class="text-right">Turns</TableHead>
        <TableHead>Issues</TableHead>
        <TableHead class="w-10"><span class="sr-only">Actions</span></TableHead>
      </TableRow>
    </TableHeader>
    <TableBody :class="CARD_BODY">
      <TableRow
        v-for="r in rows"
        :key="r.id"
        :class="CARD_ROW"
        class="group relative"
        data-testid="conversation-row"
        :data-conversation-ref="r.ref"
      >
        <TableCell
          :class="CARD_CELL"
          class="max-w-0 max-md:col-span-2 max-md:max-w-none"
        >
          <RouterLink
            :to="rowTo(r)"
            class="block truncate font-medium outline-none after:absolute after:inset-0 focus-visible:underline max-md:line-clamp-2 max-md:whitespace-normal"
            :class="isFallback(r) ? 'text-muted-foreground' : ''"
            data-testid="conversation-link"
          >
            <span
              data-testid="conversation-name"
              :data-origin="nameOf(r).origin"
              >{{ nameOf(r).label }}</span
            >
          </RouterLink>
        </TableCell>
        <TableCell
          :class="CARD_CELL"
          class="text-muted-foreground max-md:col-span-2 max-md:text-sm"
          data-testid="conversation-secondary"
        >
          <RouterLink
            v-if="r.principalRef !== null"
            :to="{
              path: pathOf('conversations'),
              query: { user: r.principalRef },
            }"
            class="relative z-10 hover:text-foreground hover:underline"
            data-testid="conversation-user-link"
            >{{ r.principalRef }}</RouterLink><span v-else class="italic"
            >No user</span
          >
          · {{ agentName(r)
          }}<span class="md:hidden"> · {{ plural(r.turnCount, "turn") }}</span>
        </TableCell>
        <TableCell
          :class="CARD_CELL"
          class="text-muted-foreground tabular-nums max-md:text-sm"
          >{{ formatDateTime(r.lastSeen) }}</TableCell
        >
        <TableCell
          :class="CARD_CELL"
          class="text-right tabular-nums max-md:hidden"
          >{{ r.turnCount
          }}<span class="sr-only">
            {{ r.turnCount === 1 ? "turn" : "turns" }}</span
          ></TableCell
        >
        <TableCell :class="CARD_CELL" class="max-md:col-span-2">
          <IssueIcons :counts="r.omissionsByKind" />
        </TableCell>
        <TableCell :class="CARD_CELL" class="max-md:col-span-2">
          <button
            type="button"
            class="relative z-10 inline-flex h-7 w-fit items-center gap-1.5 rounded-md text-xs text-muted-foreground hover:text-foreground focus-visible:opacity-100 md:size-7 md:justify-center md:opacity-0 md:transition-opacity md:group-hover:opacity-100 md:hover:bg-accent"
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
        </TableCell>
      </TableRow>
    </TableBody>
  </Table>
</template>
