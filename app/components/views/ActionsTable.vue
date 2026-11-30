<script setup lang="ts">
/**
 * Tool calls by end user: identity, tool, status, locality, conversation (its name) and turn
 * ("Turn N", the number the turn page shows).
 */
import type { RouteLocationRaw } from "vue-router";
import type { ActionCall } from "#shared/actions";
import { Badge } from "@/components/ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime, statusHint, statusLabel } from "@/lib/format";
import { displayName } from "#shared/display-name";

defineProps<{
  rows: ActionCall[];
  /** Link to the turn timeline of a row. */
  turnTo: (row: ActionCall) => RouteLocationRaw;
  /** Link to the conversation of a row; null for a call with none. Without it the id is plain text. */
  conversationTo?: (row: ActionCall) => RouteLocationRaw | null;
}>();

/** The conversation name of a call; null when it has no conversation. */
function conversationName(a: ActionCall): string | null {
  if (a.conversationTopics === null || a.conversationFirstSeen === null) {
    return null;
  }
  return displayName({
    kind: "conversation",
    sdkTitle: a.conversationTitle,
    topics: a.conversationTopics,
    startedAt: a.conversationFirstSeen,
  }).label;
}
</script>

<template>
  <div class="rounded-lg border border-border bg-card">
    <Table data-testid="actions-table">
      <TableHeader>
        <TableRow>
          <TableHead>End user</TableHead>
          <TableHead>Tool</TableHead>
          <TableHead>Status</TableHead>
          <TableHead>Where</TableHead>
          <TableHead>When</TableHead>
          <TableHead>Conversation</TableHead>
          <TableHead class="text-right">Turn</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        <TableRow
          v-for="a in rows"
          :key="a.id"
          data-testid="action-row"
          :data-status="a.status ?? 'unknown'"
          :data-tool-call-id="a.id"
        >
          <TableCell class="font-mono text-[13px]" data-testid="action-user">
            <span v-if="a.userRef !== null">{{ a.userRef }}</span>
            <span v-else class="font-sans text-muted-foreground"
              >unattributed</span
            >
          </TableCell>
          <TableCell class="font-mono text-[13px]" data-testid="action-tool">{{
            a.toolName
          }}</TableCell>
          <TableCell>
            <Badge
              :variant="
                a.status === 'error'
                  ? 'destructive'
                  : a.status === 'ok'
                    ? 'soft'
                    : 'outline'
              "
              :title="statusHint(a.status)"
              data-testid="action-status"
              >{{ statusLabel(a.status) }}</Badge
            >
          </TableCell>
          <TableCell
            class="text-muted-foreground"
            :title="
              a.remote
                ? 'Remote: the call crossed a process boundary (client and server spans).'
                : 'Local: the tool ran inside the agent process; there is no server span.'
            "
            >{{ a.remote ? "remote" : "local" }}</TableCell
          >
          <TableCell class="text-muted-foreground">{{
            formatDateTime(a.occurredAt)
          }}</TableCell>
          <TableCell class="max-w-72 text-sm text-muted-foreground">
            <NuxtLink
              v-if="conversationTo && conversationTo(a) !== null"
              :to="conversationTo(a) ?? ''"
              class="block truncate text-primary hover:underline"
              :title="conversationName(a) ?? undefined"
              data-testid="action-conversation-link"
              >{{ conversationName(a) }}</NuxtLink
            >
            <span v-else-if="conversationName(a) !== null">{{
              conversationName(a)
            }}</span>
            <span v-else class="font-mono text-xs">none</span>
          </TableCell>
          <TableCell class="text-right">
            <NuxtLink
              :to="turnTo(a)"
              class="font-mono text-[13px] text-primary hover:underline"
              data-testid="action-turn-link"
            >
              Turn {{ a.turnSeq ?? a.turnId }}
            </NuxtLink>
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>
  </div>
</template>
