<script setup lang="ts">
/** Tool calls by end user: identity, tool, status, locality, conversation and turn. */
import type { RouteLocationRaw } from "vue-router";
import type { UserAction } from "@/components/views/types";
import { Badge } from "@/components/ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime } from "@/lib/format";

defineProps<{
  rows: UserAction[];
  /** Link to the turn timeline of a row. */
  turnTo: (row: UserAction) => RouteLocationRaw;
}>();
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
          :key="a.toolCallId"
          data-testid="action-row"
          :data-status="a.status"
          :data-tool-call-id="a.toolCallId"
        >
          <TableCell class="font-mono text-[13px]" data-testid="action-user">{{
            a.principalRef
          }}</TableCell>
          <TableCell class="font-mono text-[13px]" data-testid="action-tool">{{
            a.toolName
          }}</TableCell>
          <TableCell>
            <Badge
              :variant="a.status === 'error' ? 'destructive' : 'soft'"
              data-testid="action-status"
              >{{ a.status }}</Badge
            >
          </TableCell>
          <TableCell class="text-muted-foreground">{{
            a.remote ? "remote" : "local"
          }}</TableCell>
          <TableCell class="text-muted-foreground">{{
            formatDateTime(a.occurredAt)
          }}</TableCell>
          <TableCell class="font-mono text-xs text-muted-foreground">{{
            a.conversationKey
          }}</TableCell>
          <TableCell class="text-right">
            <NuxtLink
              :to="turnTo(a)"
              class="font-mono text-[13px] text-primary hover:underline"
              data-testid="action-turn-link"
            >
              #{{ a.turnId }}
            </NuxtLink>
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>
  </div>
</template>
