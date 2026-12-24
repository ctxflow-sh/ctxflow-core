<script setup lang="ts">
/**
 * Conversations as dense rows people can read: the name (`displayName`) is the row link; user and
 * agent, time, turns, cost and issue icons follow. The id is behind a copy button only, never the name. A
 * table from `lg`, a card per conversation below: the seven columns do not fit a tablet.
 */
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { RouterLink } from "vue-router";
import { Check, Copy } from "@lucide/vue";
import { useClipboard, useMediaQuery } from "@vueuse/core";
import type { RouteLocationRaw } from "vue-router";
import IssueIcons from "@/components/views/IssueIcons.vue";
import RowCost from "@/components/views/RowCost.vue";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { CARDS_LG } from "@/lib/table-cards";
import { formatDateTime, plural } from "@/lib/format";
import { displayName } from "#shared/display-name";
import type { AnalyticsConversationSummaryBody as ConversationSummary } from "@/generated/api/types.gen";

defineProps<{
  rows: ConversationSummary[];
  rowTo: (row: ConversationSummary) => RouteLocationRaw;
}>();

const pathOf = useEnvPathOf();
/** The cost has its own column from `lg` and goes with the number of turns below: one of the two is drawn. */
const inColumn = useMediaQuery("(min-width: 1024px)");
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
    :class="CARDS_LG.table"
    aria-label="Conversations"
    data-testid="conversation-list"
  >
    <TableHeader class="max-lg:sr-only">
      <TableRow>
        <TableHead class="w-[44%]">Conversation</TableHead>
        <TableHead>User · agent</TableHead>
        <TableHead>Last activity</TableHead>
        <TableHead class="text-right">Turns</TableHead>
        <TableHead class="text-right">Cost</TableHead>
        <TableHead>Issues</TableHead>
        <TableHead class="w-10"><span class="sr-only">Actions</span></TableHead>
      </TableRow>
    </TableHeader>
    <TableBody :class="CARDS_LG.body">
      <TableRow
        v-for="r in rows"
        :key="r.id"
        :class="CARDS_LG.row"
        class="group relative"
        data-testid="conversation-row"
        :data-conversation-ref="r.ref"
      >
        <TableCell
          :class="CARDS_LG.cell"
          class="max-w-0 max-lg:col-span-2 max-lg:max-w-none"
        >
          <RouterLink
            :to="rowTo(r)"
            class="block truncate font-medium outline-none after:absolute after:inset-0 focus-visible:underline max-lg:line-clamp-2 max-lg:whitespace-normal"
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
          :class="CARDS_LG.cell"
          class="text-muted-foreground max-lg:col-span-2 max-lg:text-sm"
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
          }}<span class="lg:hidden"> · {{ plural(r.turnCount, "turn") }}</span
          ><template v-if="!inColumn && r.cost">
            ·
            <template v-if="r.cost.amount === null">Cost: </template
            ><RowCost :cost="r.cost"
          /></template>
        </TableCell>
        <TableCell
          :class="CARDS_LG.cell"
          class="text-muted-foreground tabular-nums max-lg:text-sm"
          >{{ formatDateTime(r.lastSeen) }}</TableCell
        >
        <TableCell
          :class="CARDS_LG.cell"
          class="text-right tabular-nums max-lg:hidden"
          >{{ r.turnCount
          }}<span class="sr-only">
            {{ r.turnCount === 1 ? "turn" : "turns" }}</span
          ></TableCell
        >
        <TableCell
          :class="CARDS_LG.cell"
          class="text-right tabular-nums max-lg:hidden"
        >
          <RowCost v-if="inColumn && r.cost" :cost="r.cost" />
        </TableCell>
        <TableCell :class="CARDS_LG.cell" class="max-lg:col-span-2">
          <IssueIcons :counts="r.omissionsByKind" />
        </TableCell>
        <TableCell :class="CARDS_LG.cell" class="max-lg:col-span-2">
          <button
            type="button"
            class="relative z-10 inline-flex h-7 w-fit items-center gap-1.5 rounded-md text-xs text-muted-foreground hover:text-foreground focus-visible:opacity-100 lg:size-7 lg:justify-center lg:opacity-0 lg:transition-opacity lg:group-hover:opacity-100 lg:hover:bg-accent"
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
            <span class="lg:hidden">Copy ID</span>
          </button>
        </TableCell>
      </TableRow>
    </TableBody>
  </Table>
</template>
