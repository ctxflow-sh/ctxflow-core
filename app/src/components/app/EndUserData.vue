<script setup lang="ts">
/**
 * End-user data of a project: search by end-user ID, see what exists per environment, erase it
 * behind `ConfirmDialog`. Presentational: the parent runs the search and the erase.
 */
import { Loader2Icon, SearchIcon } from "@lucide/vue";
import { computed, ref } from "vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import PageNote from "@/components/app/PageNote.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import { useClientNow } from "@/composables/useClientNow";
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
import { MAX_LABELED_TRACES } from "#shared/end-user-erasure";
import { formatDay, plural } from "@/lib/format";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import type {
  ErasurePendingItemBody as PendingErasureItem,
  ErasureSharedBody as SharedData,
} from "@/generated/api/types.gen";

/** Count columns of the result table, in order; `key` is the field of a row and of the totals. */
const COUNT_COLUMNS = [
  { key: "traces", label: "Traces" },
  { key: "spans", label: "Spans" },
  { key: "conversations", label: "Conversations" },
  { key: "turns", label: "Turns" },
  { key: "scores", label: "Scores given" },
] as const;

const props = defineProps<{
  /** Result of the last search; `null` before any search. */
  result: {
    userId: string;
    rows: EndUserCounts[];
    shared: SharedData;
  } | null;
  searching?: boolean;
  erasing?: boolean;
  /** A cancel of the pending erasure is running. */
  cancelling?: boolean;
  canErase?: boolean;
  /** An erasure inside its grace period for the searched user; the counts are hidden by then. */
  pending?: PendingErasure | null;
  /** The pending erasures of the project; `null` while they load or after a failure. */
  erasures?: PendingErasureItem[] | null;
  /** The load of the pending erasures failed. */
  erasuresFailed?: boolean;
  /** The `user.id` whose cancel from the list is running. */
  cancellingId?: string | null;
}>();
const emit = defineEmits<{
  search: [userId: string];
  erase: [userId: string];
  "cancel-erase": [userId: string];
  "retry-erasures": [];
}>();

const now = useClientNow();
/** True once the grace period of a row is over: the sweep erases it and a cancel gets a 409. */
const isErasing = (e: PendingErasureItem): boolean =>
  now.value !== null && Date.parse(e.eraseAt) <= now.value;

const query = ref("");
const confirmOpen = ref(false);

const totals = computed(() => {
  const rows = props.result?.rows ?? [];
  const sum = (key: (typeof COUNT_COLUMNS)[number]["key"]): number =>
    rows.reduce((a, r) => a + r[key], 0);
  return {
    traces: sum("traces"),
    spans: sum("spans"),
    conversations: sum("conversations"),
    turns: sum("turns"),
    scores: sum("scores"),
  };
});
/** Scores can be all there is: the trace they are on may never have arrived, or name no user. */
const found = computed(
  () => totals.value.traces > 0 || totals.value.scores > 0,
);
/** True when the traces hold more than this user's own turns (it is erased with them). */
const hasShared = computed(() => {
  const sh = props.result?.shared;
  return (
    sh !== undefined &&
    (sh.users.length > 0 || sh.unresolvedTurns > 0 || sh.partial)
  );
});
</script>

<template>
  <div class="flex min-h-0 flex-1 flex-col" data-testid="end-user-data">
    <PageNote>
      Find what a user left in this project by the end-user ID your app sends,
      and erase it on request.
    </PageNote>

    <form
      class="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1.5 border-b border-border px-3.5 py-2"
      @submit.prevent="query.trim() !== '' && emit('search', query.trim())"
    >
      <Label for="end-user-id" class="text-sm">End-user ID</Label>
      <Input
        id="end-user-id"
        v-model="query"
        size="sm"
        aria-describedby="end-user-id-help"
        placeholder="user_8f3a21"
        class="w-full font-mono sm:w-80"
        autocomplete="off"
        data-testid="end-user-id"
        :disabled="searching"
      />
      <Button
        type="submit"
        variant="outline"
        size="sm"
        data-testid="end-user-search"
        :disabled="searching || query.trim() === ''"
      >
        <SearchIcon />
        {{ searching ? "Searching…" : "Search" }}
      </Button>
      <p
        id="end-user-id-help"
        class="text-xs text-muted-foreground"
        data-testid="end-user-id-help"
      >
        The end-user ID your app sends, for example an email or an internal id.
      </p>
    </form>

    <div class="grid min-h-0 flex-1 lg:grid-cols-2">
      <Panel
        v-if="canErase"
        scroll
        :border="['b', 'r']"
        data-testid="pending-erasures"
      >
        <template #header>
          <PanelHeader
            title="Pending erasures"
            :count="erasures ? erasures.length : undefined"
          />
        </template>
        <p
          v-if="erasuresFailed"
          class="flex items-center gap-3 px-3.5 py-3 text-sm text-muted-foreground"
          role="alert"
          data-testid="pending-erasures-error"
        >
          Could not load the pending erasures.
          <Button
            size="sm"
            variant="outline"
            data-testid="pending-erasures-retry"
            @click="emit('retry-erasures')"
          >
            Retry
          </Button>
        </p>
        <p
          v-else-if="!erasures"
          class="px-3.5 py-3 text-sm text-muted-foreground"
          role="status"
          data-testid="pending-erasures-loading"
        >
          Loading pending erasures…
        </p>
        <p
          v-else-if="erasures.length === 0"
          class="px-3.5 py-3 text-sm text-muted-foreground"
          data-testid="pending-erasures-empty"
        >
          No erasure is pending.
        </p>
        <Table
          v-else
          size="dense"
          :class="CARD_TABLE"
          data-testid="pending-erasures-table"
        >
          <TableHeader :class="CARD_HEAD">
            <TableRow>
              <TableHead>End-user ID</TableHead>
              <TableHead>Requested by</TableHead>
              <TableHead>Erased for good</TableHead>
              <TableHead class="text-right">Action</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody :class="CARD_BODY">
            <TableRow
              v-for="e in erasures"
              :key="e.userId"
              :class="CARD_ROW"
              :data-testid="`pending-erasure-${e.userId}`"
            >
              <TableCell :class="CARD_CELL" class="font-mono">{{
                e.userId
              }}</TableCell>
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                data-label="Requested by"
                >{{ e.requestedBy ?? "Unknown member" }}</TableCell
              >
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                data-label="Erased for good"
                >{{ formatDay(e.eraseAt) }}</TableCell
              >
              <TableCell
                :class="CARD_CELL"
                class="text-right max-md:col-start-2 max-md:row-span-2 max-md:row-start-1 max-md:self-center"
              >
                <span
                  v-if="isErasing(e)"
                  class="text-sm text-muted-foreground"
                  :data-testid="`pending-erasure-erasing-${e.userId}`"
                  >Erasing now</span
                >
                <Button
                  v-else
                  size="sm"
                  variant="outline"
                  :disabled="
                    cancellingId !== null && cancellingId !== undefined
                  "
                  :aria-label="`Cancel the erasure of ${e.userId}`"
                  :data-testid="`pending-erasure-cancel-${e.userId}`"
                  @click="emit('cancel-erase', e.userId)"
                >
                  <Loader2Icon
                    v-if="cancellingId === e.userId"
                    class="animate-spin"
                  />
                  Cancel
                </Button>
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </Panel>

      <Panel scroll :border="['b']">
        <template #header><PanelHeader title="Result" /></template>

        <div v-if="pending" class="p-3.5">
          <Alert status="warning" data-testid="end-user-pending">
            <AlertTitle class="font-medium"
              >Erasure pending for
              <span class="font-mono">{{ pending.userId }}</span></AlertTitle
            >
            <AlertDescription class="gap-3">
              <p data-testid="end-user-pending-text">
                The traces, turns and conversations of this user are hidden from
                every view now. The stored spans and their text are erased for
                good on {{ formatDay(pending.eraseAt) }}; until then you can
                cancel and they come back. The erasure takes whole traces: if a
                trace of this user also held turns of other users, those turns
                are hidden and erased too.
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
        </div>

        <p
          v-else-if="result && !found"
          class="px-3.5 py-3 text-sm text-muted-foreground"
          data-testid="end-user-empty"
        >
          Nothing found for
          <span class="font-mono text-foreground">{{ result.userId }}</span>.
          Nothing to erase.
        </p>

        <template v-else-if="result">
          <Table size="dense" :class="CARD_TABLE" data-testid="end-user-counts">
            <TableHeader :class="CARD_HEAD">
              <TableRow>
                <TableHead>Environment</TableHead>
                <TableHead class="text-right">Traces</TableHead>
                <TableHead class="text-right">Spans</TableHead>
                <TableHead class="text-right">Conversations</TableHead>
                <TableHead class="text-right">Turns</TableHead>
                <TableHead class="text-right">Scores given</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody :class="CARD_BODY">
              <TableRow
                v-for="r in result.rows"
                :key="r.environment"
                :class="CARD_ROW"
                :data-testid="`end-user-row-${r.environment}`"
              >
                <TableCell
                  :class="CARD_CELL"
                  class="font-medium max-md:col-span-2"
                  >{{ r.environment }}</TableCell
                >
                <TableCell
                  v-for="c in COUNT_COLUMNS"
                  :key="c.key"
                  :class="[CARD_CELL, CARD_LABELLED]"
                  class="text-right tabular-nums"
                  :data-label="c.label"
                  >{{ r[c.key] }}</TableCell
                >
              </TableRow>
            </TableBody>
            <TableFooter :class="CARD_BODY">
              <TableRow :class="CARD_ROW">
                <TableCell :class="CARD_CELL" class="max-md:col-span-2"
                  >Total</TableCell
                >
                <TableCell
                  v-for="c in COUNT_COLUMNS"
                  :key="c.key"
                  :class="[CARD_CELL, CARD_LABELLED]"
                  class="text-right tabular-nums"
                  :data-label="c.label"
                  >{{ totals[c.key] }}</TableCell
                >
              </TableRow>
            </TableFooter>
          </Table>
          <p
            class="px-3.5 pt-2 text-sm text-muted-foreground"
            data-testid="end-user-counts-scores"
          >
            "Scores given" are only the scores this user gave. An erasure also
            deletes every score on the erased traces, also those of your team
            and of judges.
          </p>
          <p
            v-if="result.shared.partial"
            class="px-3.5 py-2 text-sm text-muted-foreground"
            data-testid="end-user-counts-partial"
          >
            Spans, conversations and turns are at least these numbers: only the
            first {{ MAX_LABELED_TRACES }} traces per environment were checked.
          </p>
          <div class="flex justify-end px-3.5 py-3">
            <Button
              variant="destructive"
              size="sm"
              :disabled="!canErase || erasing"
              data-testid="end-user-erase-open"
              @click="confirmOpen = true"
            >
              Erase this user's data
            </Button>
          </div>
          <p v-if="!canErase" class="px-3.5 pb-3 text-sm text-muted-foreground">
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
                {{ plural(totals.traces, "trace") }}, including spans of other
                parties in the same traces. The counts above are this user's own
                turns and spans{{ result.shared.partial ? " (at least)" : "" }}.
              </li>
              <li data-testid="end-user-erase-scores">
                Every score on these traces is deleted, also those of your team
                and of judges. The scores this user gave on any other trace are
                deleted too. This user gave
                {{ plural(totals.scores, "score") }}; the total that is deleted
                can be much higher. The scores of conversations shared with
                other people are hidden at once and deleted when the erasure
                closes.
              </li>
              <li>
                The evidence ledger keeps a tombstone per row, so the chain
                still verifies.
              </li>
              <li>
                Their traces, turns and conversations disappear from every view
                at once. A trace is erased whole: the turns and marks of other
                users in these traces are listed below, when there are any.
              </li>
              <li>An audit record of this erasure is kept.</li>
            </ul>
            <div
              v-if="hasShared"
              class="mt-3 rounded-md border border-destructive/40 bg-destructive/5 p-3"
              role="alert"
              data-testid="end-user-erase-shared"
            >
              <p class="font-medium" data-testid="end-user-erase-shared-text">
                These traces also hold more than this user's own turns. All of
                it will be erased too:
              </p>
              <ul class="mt-1.5 list-disc space-y-1 pl-5">
                <li
                  v-for="g in result.shared.users"
                  :key="`${g.environment}-${g.userRef}`"
                  :data-testid="`end-user-erase-shared-${g.environment}-${g.userRef}`"
                >
                  <span class="font-mono">{{ g.userRef }}</span>
                  ({{ g.environment }}):
                  {{
                    g.turns > 0
                      ? plural(g.turns, "turn")
                      : "marked on spans; no turn resolves to them"
                  }}<template v-if="g.conversations.length > 0"
                    >, conversations
                    <span class="font-mono">{{
                      g.conversations.join(", ")
                    }}</span></template
                  >
                </li>
                <li
                  v-if="result.shared.usersMore > 0"
                  data-testid="end-user-erase-shared-more"
                >
                  and {{ plural(result.shared.usersMore, "more end user") }}
                </li>
                <li
                  v-if="result.shared.unresolvedTurns > 0"
                  data-testid="end-user-erase-shared-unresolved"
                >
                  {{ plural(result.shared.unresolvedTurns, "turn") }} resolve to
                  no end user (they can include this user's)
                </li>
                <li
                  v-if="result.shared.partial"
                  data-testid="end-user-erase-shared-partial"
                >
                  Only the first {{ MAX_LABELED_TRACES }} traces per environment
                  were checked: there can be more.
                </li>
              </ul>
            </div>
            <p class="text-muted-foreground" data-testid="end-user-erase-grace">
              Grace period: the data is hidden at once and erased for good after
              {{ PURGE_GRACE_DAYS }} days. Until then the stored spans and text
              stay, and an owner or an admin can cancel the erasure to bring
              everything back.
            </p>
          </ConfirmDialog>
        </template>

        <p v-else class="px-3.5 py-3 text-sm text-muted-foreground">
          Search an end-user ID to see what it left in each environment.
        </p>
      </Panel>
    </div>
  </div>
</template>
