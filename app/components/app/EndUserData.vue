<script setup lang="ts">
/**
 * End-user data of a project: search by `user.id`, see what exists per environment, erase it
 * behind `ConfirmDialog`. Presentational: the parent runs the search and the erase.
 */
import { SearchIcon } from "@lucide/vue";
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
import type { EndUserCounts } from "@/lib/account-data";
import { plural } from "@/lib/format";

const props = defineProps<{
  /** Result of the last search; `null` before any search. */
  result: { userId: string; rows: EndUserCounts[] } | null;
  searching?: boolean;
  erasing?: boolean;
  canErase?: boolean;
}>();
const emit = defineEmits<{
  search: [userId: string];
  erase: [userId: string];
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

    <div
      v-if="result && !found"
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
          <li>Conversations and turns are rebuilt without them.</li>
          <li>An audit record of this erase is kept.</li>
        </ul>
        <p class="text-muted-foreground">
          This is immediate and cannot be undone.
        </p>
      </ConfirmDialog>
    </template>
  </div>
</template>
