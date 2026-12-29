<script setup lang="ts">
/**
 * Per-user summary of the actions: calls, failures, remote/local and last call, plus the
 * unattributed bucket. A row selects the user as the filter of the calls list.
 */
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { RouterLink } from "vue-router";
import { Badge } from "@/components/ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { formatDateTime } from "@/lib/format";
import { LOCAL_HINT, REMOTE_HINT } from "@/lib/operation-text";
import { TIGHT } from "@/lib/table-cards";
import type {
  AnalyticsActionTotalsBody as ActionTotals,
  AnalyticsActionUsersPageBody as ActionUsersPage,
} from "@/generated/api/types.gen";

const pathOf = useEnvPathOf();

defineProps<{
  page: ActionUsersPage;
  /** User id currently filtered; null when none. */
  selectedUser: string | null;
  unattributedSelected: boolean;
}>();
defineEmits<{ selectUser: [userRef: string]; selectUnattributed: [] }>();

/** Last call time, or a dash when the bucket has no calls. */
function lastCall(t: ActionTotals): string {
  return t.lastCallAt === null ? "-" : formatDateTime(t.lastCallAt, false);
}
</script>

<template>
  <div>
    <Table size="dense" :class="TIGHT" data-testid="action-users-table">
      <TableHeader>
        <TableRow>
          <TableHead>End user</TableHead>
          <TableHead class="text-right">Calls</TableHead>
          <TableHead class="text-right">Failed</TableHead>
          <TableHead class="text-right"
            ><span class="inline-flex items-center gap-1"
              >Remote<InfoPopover
                label="remote calls"
                :text="REMOTE_HINT"
                testid="action-users-remote-info" /></span
          ></TableHead>
          <TableHead class="text-right"
            ><span class="inline-flex items-center gap-1"
              >Local<InfoPopover
                label="local calls"
                :text="LOCAL_HINT"
                testid="action-users-local-info" /></span
          ></TableHead>
          <TableHead>Last call</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        <TableRow
          v-for="u in page.items"
          :key="u.userRef"
          class="cursor-pointer"
          :data-state="selectedUser === u.userRef ? 'selected' : undefined"
          data-testid="action-users-row"
          :data-user-ref="u.userRef"
          @click="$emit('selectUser', u.userRef)"
        >
          <TableCell class="font-mono text-[13px]"
            >{{ u.userRef }}
            <RouterLink
              :to="{
                path: pathOf('conversations'),
                query: { user: u.userRef },
              }"
              class="ml-2 font-sans text-xs text-primary hover:underline"
              data-testid="action-user-conversations-link"
              @click.stop
              >Conversations</RouterLink
            ></TableCell
          >
          <TableCell class="text-right tabular-nums">{{ u.calls }}</TableCell>
          <TableCell class="text-right tabular-nums">
            <Badge v-if="u.failures > 0" variant="destructive">{{
              u.failures
            }}</Badge>
            <span v-else class="text-muted-foreground">0</span>
          </TableCell>
          <TableCell class="text-right tabular-nums">{{
            u.remoteCalls
          }}</TableCell>
          <TableCell class="text-right tabular-nums">{{
            u.localCalls
          }}</TableCell>
          <TableCell class="text-muted-foreground">{{ lastCall(u) }}</TableCell>
        </TableRow>
        <TableRow
          v-if="page.unattributed"
          class="cursor-pointer bg-warning/5"
          :data-state="unattributedSelected ? 'selected' : undefined"
          data-testid="action-unattributed-row"
          @click="$emit('selectUnattributed')"
        >
          <TableCell class="text-sm whitespace-normal">
            Unattributed
            <span class="text-xs text-muted-foreground"
              >(the turn names no user)</span
            >
          </TableCell>
          <TableCell class="text-right tabular-nums">{{
            page.unattributed.calls
          }}</TableCell>
          <TableCell class="text-right tabular-nums">{{
            page.unattributed.failures
          }}</TableCell>
          <TableCell class="text-right tabular-nums">{{
            page.unattributed.remoteCalls
          }}</TableCell>
          <TableCell class="text-right tabular-nums">{{
            page.unattributed.localCalls
          }}</TableCell>
          <TableCell class="text-muted-foreground">{{
            lastCall(page.unattributed)
          }}</TableCell>
        </TableRow>
      </TableBody>
    </Table>
  </div>
</template>
