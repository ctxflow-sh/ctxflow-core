<script setup lang="ts">
/** Conversations list. Each row carries the facts that tell where to look first. */
import type { RouteLocationRaw } from "vue-router";
import type { ConversationSummary } from "#shared/agent-read";
import { SIGNAL_CATALOG } from "#shared/capabilities";
import { OMISSION_CATALOG } from "#shared/omissions";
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
  rows: ConversationSummary[];
  /** Where a row leads (the turn timeline of the conversation). */
  rowTo: (row: ConversationSummary) => RouteLocationRaw;
}>();

/** Tooltip of a cell that needs S3: the integration that unlocks it, from the signal catalog. */
const NEEDS_TOOLS = `Needs S3 ${SIGNAL_CATALOG.S3.name}: ${SIGNAL_CATALOG.S3.unlockedBy}`;

/** Tooltip of an omission count that does not cover every kind: the kinds left out and why (server reasons). */
function missingKinds(row: ConversationSummary): string {
  return row.omissionKindsUnavailable
    .map((k) => `${OMISSION_CATALOG[k.kind].label}: ${k.reason}`)
    .join("\n");
}
</script>

<template>
  <div class="rounded-lg border border-border bg-card">
    <Table data-testid="conversations-table">
      <TableHeader>
        <TableRow>
          <TableHead>Conversation</TableHead>
          <TableHead>End user</TableHead>
          <TableHead>Last activity</TableHead>
          <TableHead class="text-right">Turns</TableHead>
          <TableHead class="text-right">Tools</TableHead>
          <TableHead class="text-right">Failed</TableHead>
          <TableHead class="text-right">Omissions</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        <TableRow
          v-for="r in rows"
          :key="r.id"
          class="group relative"
          data-testid="conversation-row"
          :data-conversation-id="r.id"
        >
          <TableCell>
            <NuxtLink
              :to="rowTo(r)"
              class="flex flex-col outline-none after:absolute after:inset-0 hover:underline focus-visible:underline"
              data-testid="conversation-link"
            >
              <span class="font-mono text-[13px]">{{ r.key }}</span>
              <span class="text-xs text-muted-foreground">{{
                r.agent?.name ?? r.agent?.serviceName ?? "Unknown agent"
              }}</span>
            </NuxtLink>
          </TableCell>
          <TableCell>
            <span
              v-if="r.principalRef !== null"
              class="font-mono text-[13px]"
              data-testid="cell-user"
              >{{ r.principalRef }}</span
            >
            <span
              v-else
              class="text-xs text-muted-foreground italic"
              title="No user.id on the spans (S2 Identity)"
              data-testid="cell-user-missing"
              >no user id</span
            >
          </TableCell>
          <TableCell class="text-muted-foreground">{{
            formatDateTime(r.lastSeen)
          }}</TableCell>
          <TableCell class="text-right tabular-nums" data-testid="cell-turns">{{
            r.turnCount
          }}</TableCell>
          <TableCell class="text-right tabular-nums" data-testid="cell-tools">
            <template v-if="r.toolCalls !== null">{{ r.toolCalls }}</template>
            <span v-else class="text-muted-foreground" :title="NEEDS_TOOLS"
              >n/a</span
            >
          </TableCell>
          <TableCell class="text-right" data-testid="cell-failed">
            <template v-if="r.failedToolCalls !== null">
              <Badge v-if="r.failedToolCalls > 0" variant="destructive">{{
                r.failedToolCalls
              }}</Badge>
              <span v-else class="text-muted-foreground tabular-nums">0</span>
            </template>
            <span v-else class="text-muted-foreground" :title="NEEDS_TOOLS"
              >n/a</span
            >
          </TableCell>
          <TableCell class="text-right" data-testid="cell-omissions">
            <div
              v-if="r.omissions !== null"
              class="flex items-center justify-end gap-1.5"
            >
              <Badge v-if="r.omissions > 0" variant="soft">{{
                r.omissions
              }}</Badge>
              <span v-else class="text-muted-foreground tabular-nums">0</span>
              <span
                v-if="r.omissionKindsUnavailable.length > 0"
                class="cursor-help text-[11px] text-warning"
                :title="`Partial count. Not counted:\n${missingKinds(r)}`"
                data-testid="cell-omissions-partial"
                >partial</span
              >
            </div>
            <span
              v-else
              class="cursor-help text-muted-foreground"
              :title="`Not available:\n${missingKinds(r)}`"
              data-testid="cell-omissions-na"
              >n/a</span
            >
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>
  </div>
</template>
