<script setup lang="ts">
/**
 * End-user data of a project: search by `user.id`, see what exists per environment, erase it
 * behind `ConfirmDialog`. Presentational: the parent runs the search and the erase.
 */
import { Loader2Icon, SearchIcon } from "@lucide/vue";
import { computed, ref } from "vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Table,
  TableBody,
  TableCell,
  TableFooter,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  PURGE_GRACE_DAYS,
  type EndUserCounts,
  type PendingErasure,
} from "@/lib/account-data";
import { formatDay, plural } from "@/lib/format";

const props = defineProps<{
  /** Result of the last search; `null` before any search. */
  result: { userId: string; rows: EndUserCounts[] } | null;
  searching?: boolean;
  erasing?: boolean;
  /** A cancel of the pending erasure is running. */
  cancelling?: boolean;
  canErase?: boolean;
  /** An erasure inside its grace period for the searched user; the counts are hidden by then. */
  pending?: PendingErasure | null;
}>();
const emit = defineEmits<{
  search: [userId: string];
  erase: [userId: string];
  "cancel-erase": [userId: string];
}>();

const query = ref("");
const confirmOpen = ref(false);

const totals = computed(() => {
  const rows = props.result?.rows ?? [];
  const sum = (key: "traces" | "spans" | "conversations" | "turns"): number =>
    rows.reduce((a, r) => a + r[key], 0);
  return {
    traces: sum("traces"),
    spans: sum("spans"),
    conversations: sum("conversations"),
    turns: sum("turns"),
  };
});
const found = computed(() => totals.value.traces > 0);
</script>

<template>
  <div class="flex flex-col gap-4" data-testid="end-user-data">
    <div>
      <h3 class="text-sm font-medium">End-user data</h3>
      <p class="text-sm text-muted-foreground">
        Find what a user left in this project by the
        <code class="font-mono text-[13px]">user.id</code> your app sends, and
        erase it on request.
      </p>
    </div>

    <form
      class="flex items-end gap-3"
      @submit.prevent="query.trim() !== '' && emit('search', query.trim())"
    >
      <div class="flex flex-1 flex-col gap-1.75">
        <Label for="end-user-id">user.id</Label>
        <Input
          id="end-user-id"
          v-model="query"
          placeholder="user_8f3a21"
          class="font-mono"
          autocomplete="off"
          data-testid="end-user-id"
          :disabled="searching"
        />
      </div>
      <Button
        type="submit"
        variant="outline"
        data-testid="end-user-search"
        :disabled="searching || query.trim() === ''"
      >
        <SearchIcon />
        {{ searching ? "Searching…" : "Search" }}
      </Button>
    </form>

    <Alert v-if="pending" status="warning" data-testid="end-user-pending">
      <AlertTitle class="font-medium"
        >Erasure pending for
        <span class="font-mono">{{ pending.userId }}</span></AlertTitle
      >
      <AlertDescription class="gap-3">
        <p data-testid="end-user-pending-text">
          The traces, turns and conversations of this user are hidden from every
          view now. The stored spans and their text are erased for good on
          {{ formatDay(pending.eraseAt) }}; until then you can cancel and they
          come back. Other users are not affected.
        </p>
        <div v-if="canErase">
          <Button
            size="sm"
            variant="outline"
            :disabled="cancelling"
            data-testid="end-user-cancel-erase"
            @click="emit('cancel-erase', pending.userId)"
          >
            <Loader2Icon v-if="cancelling" class="animate-spin" />
            Cancel erasure
          </Button>
        </div>
      </AlertDescription>
    </Alert>

    <div
      v-else-if="result && !found"
      class="rounded-xl border border-dashed border-border px-4 py-6 text-center text-sm text-muted-foreground"
      data-testid="end-user-empty"
    >
      Nothing found for
      <span class="font-mono text-foreground">{{ result.userId }}</span>.
      Nothing to erase.
    </div>

    <template v-else-if="result">
      <div class="rounded-xl border border-border bg-card">
        <Table data-testid="end-user-counts">
          <TableHeader>
            <TableRow>
              <TableHead>Environment</TableHead>
              <TableHead class="text-right">Traces</TableHead>
              <TableHead class="text-right">Spans</TableHead>
              <TableHead class="text-right">Conversations</TableHead>
              <TableHead class="text-right">Turns</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow
              v-for="r in result.rows"
              :key="r.environment"
              :data-testid="`end-user-row-${r.environment}`"
            >
              <TableCell class="font-medium">{{ r.environment }}</TableCell>
              <TableCell class="text-right tabular-nums">{{
                r.traces
              }}</TableCell>
              <TableCell class="text-right tabular-nums">{{
                r.spans
              }}</TableCell>
              <TableCell class="text-right tabular-nums">{{
                r.conversations
              }}</TableCell>
              <TableCell class="text-right tabular-nums">{{
                r.turns
              }}</TableCell>
            </TableRow>
          </TableBody>
          <TableFooter>
            <TableRow>
              <TableCell>Total</TableCell>
              <TableCell class="text-right tabular-nums">{{
                totals.traces
              }}</TableCell>
              <TableCell class="text-right tabular-nums">{{
                totals.spans
              }}</TableCell>
              <TableCell class="text-right tabular-nums">{{
                totals.conversations
              }}</TableCell>
              <TableCell class="text-right tabular-nums">{{
                totals.turns
              }}</TableCell>
            </TableRow>
          </TableFooter>
        </Table>
      </div>
      <div class="flex justify-end">
        <Button
          variant="destructive"
          :disabled="!canErase || erasing"
          data-testid="end-user-erase-open"
          @click="confirmOpen = true"
        >
          Erase this user's data
        </Button>
      </div>
      <p v-if="!canErase" class="text-sm text-muted-foreground">
        Only an owner or an admin can erase end-user data.
      </p>

      <ConfirmDialog
        v-model:open="confirmOpen"
        :title="`Erase the data of ${result.userId}?`"
        :expected="result.userId"
        confirm-label="Erase data"
        :loading="erasing"
        testid="end-user-erase"
        @confirm="emit('erase', result.userId)"
      >
        <ul class="list-disc space-y-1.5 pl-5">
          <li>
            Whole traces where this user appears:
            {{ plural(totals.traces, "trace") }} and
            {{ plural(totals.spans, "span") }}, including spans of other parties
            in the same traces.
          </li>
          <li>
            The evidence ledger keeps a tombstone per row, so the chain still
            verifies.
          </li>
          <li>
            Their traces, turns and conversations disappear from every view at
            once; other users stay as they are.
          </li>
          <li>An audit record of this erasure is kept.</li>
        </ul>
        <p class="text-muted-foreground" data-testid="end-user-erase-grace">
          Grace period: the data is hidden at once and erased for good after
          {{ PURGE_GRACE_DAYS }} days. Until then the stored spans and text
          stay, and an owner or an admin can cancel the erasure to bring
          everything back.
        </p>
      </ConfirmDialog>
    </template>
  </div>
</template>
