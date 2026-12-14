<script setup lang="ts">
/**
 * Tool calls by end user: identity, tool (with where it ran behind an (i)), status, time, conversation (its name) and turn
 * ("Turn N" as the turn page shows it, plain "Turn" for a turn with no conversation). A table from
 * `md`; below it a card of three lines: tool and status, end user and time, conversation and turn.
 */
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { computed } from "vue";
import { RouterLink } from "vue-router";
import type { RouteLocationRaw } from "vue-router";
import type { ActionCall } from "#shared/actions";
import InfoPopover from "@/components/views/InfoPopover.vue";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime, statusHint, statusLabel } from "@/lib/format";
import { turnLabel } from "#shared/display-name";
import { formatMs, toolLabel } from "@/lib/turn-view";
import { spanTo } from "@/lib/trace-links";
import { Badge } from "@/components/ui/badge";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";

const pathOf = useEnvPathOf();
const props = defineProps<{
  rows: ActionCall[];
  /** Link to the turn timeline of a call that has a turn. */
  turnTo: (row: { turnRef: string; id: string }) => RouteLocationRaw;
  /** Link to the conversation of a row; null for a call with none. Without it the id is plain text. */
  conversationTo?: (row: ActionCall) => RouteLocationRaw | null;
}>();

/** The conversation name of each call by call id: the title the instrumentation declared, else a plain label. */
const names = computed(
  () =>
    new Map(
      props.rows.map((a): [string, string | null] => [
        a.id,
        a.conversationRef === null
          ? null
          : (a.conversationTitle ?? "Conversation"),
      ]),
    ),
);
</script>

<template>
  <div class="rounded-lg border border-border bg-card">
    <Table :class="CARD_TABLE" data-testid="actions-table">
      <TableHeader :class="CARD_HEAD">
        <TableRow>
          <TableHead>End user</TableHead>
          <TableHead>Tool</TableHead>
          <TableHead>Status</TableHead>
          <TableHead>Access</TableHead>
          <TableHead class="text-right">Duration</TableHead>
          <TableHead>When</TableHead>
          <TableHead>Conversation</TableHead>
          <TableHead class="text-right">Turn</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody :class="CARD_BODY">
        <TableRow
          v-for="a in rows"
          :key="a.id"
          :class="CARD_ROW"
          data-testid="action-row"
          :data-status="a.status ?? 'unknown'"
          :data-tool-call-id="a.id"
        >
          <TableCell
            :class="CARD_CELL"
            class="font-mono text-[13px] max-md:col-start-1 max-md:row-start-2 max-md:truncate"
            data-testid="action-user"
          >
            <span v-if="a.userRef !== null">{{ a.userRef }}</span>
            <span v-else class="font-sans text-muted-foreground"
              >unattributed</span
            >
          </TableCell>
          <TableCell
            :class="CARD_CELL"
            class="font-mono text-[13px] max-md:col-start-1 max-md:row-start-1"
            data-testid="action-tool"
          >
            <span class="inline-flex items-center gap-1"
              >{{ toolLabel(a.toolName)
              }}<InfoPopover
                label="where the call ran"
                :text="
                  a.remote
                    ? 'Remote: the call crossed a process boundary (client and server spans).'
                    : 'Local: the tool ran inside the agent process; there is no server span.'
                "
                :data-where="a.remote ? 'remote' : 'local'"
                testid="action-where"
            /></span>
          </TableCell>
          <TableCell
            :class="CARD_CELL"
            class="max-md:col-start-2 max-md:row-start-1 max-md:empty:hidden"
          >
            <span
              v-if="statusLabel(a.status) !== null"
              class="text-sm text-destructive"
              :title="statusHint(a.status)"
              data-testid="action-status"
              >{{ statusLabel(a.status) }}</span
            >
          </TableCell>
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="max-md:col-start-1 max-md:row-start-4 max-md:empty:hidden"
            data-label="Access"
          >
            <Badge
              v-if="a.access === 'write'"
              variant="outline"
              data-testid="action-access"
              data-access="write"
              >write</Badge
            >
            <span
              v-else-if="a.access !== null"
              class="text-sm text-muted-foreground"
              data-testid="action-access"
              :data-access="a.access"
              >{{ a.access }}</span
            >
          </TableCell>
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-right text-sm text-muted-foreground tabular-nums max-md:col-start-2 max-md:row-start-4 max-md:empty:hidden"
            data-label="Duration"
            data-testid="action-duration"
            >{{
              a.durationMs === null ? "" : formatMs(a.durationMs)
            }}</TableCell
          >
          <TableCell
            :class="CARD_CELL"
            class="text-muted-foreground max-md:col-start-2 max-md:row-start-2 max-md:text-right max-md:text-sm"
            >{{ formatDateTime(a.occurredAt) }}</TableCell
          >
          <TableCell
            :class="CARD_CELL"
            class="max-w-72 text-sm text-muted-foreground max-md:col-start-1 max-md:row-start-3 max-md:max-w-none"
          >
            <RouterLink
              v-if="
                conversationTo && conversationTo(a) !== null && names.get(a.id)
              "
              :to="conversationTo(a) ?? ''"
              class="block truncate text-primary hover:underline"
              :title="names.get(a.id) ?? undefined"
              data-testid="action-conversation-link"
              >{{ names.get(a.id) }}</RouterLink
            >
            <span v-else-if="names.get(a.id)">{{ names.get(a.id) }}</span>
            <span v-else class="font-mono text-xs">none</span>
          </TableCell>
          <TableCell
            :class="CARD_CELL"
            class="text-right max-md:col-start-2 max-md:row-start-3"
          >
            <RouterLink
              v-if="a.turnRef !== null"
              :to="turnTo({ turnRef: a.turnRef, id: a.id })"
              class="font-mono text-[13px] text-primary hover:underline"
              data-testid="action-turn-link"
            >
              {{ turnLabel(null) }}
            </RouterLink>
            <RouterLink
              :to="spanTo(pathOf, a.span)"
              class="ml-3 text-xs text-primary hover:underline"
              data-testid="action-span-link"
              >View span</RouterLink
            >
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>
  </div>
</template>
