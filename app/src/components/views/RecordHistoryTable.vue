<script setup lang="ts">
/**
 * The version history of a record: one dense row per write, newest first, with its version, time,
 * writer and outcome. A row is selectable (the page keeps the choice in the URL) and opens the lineage
 * and the detail of that write in a panel. A table from `md`; a card per write below.
 */

import { RouterLink } from "vue-router";
import { CircleCheck, CircleX } from "@lucide/vue";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime } from "@/lib/format";
import { writtenVersion } from "@/lib/operation-text";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import { spanTo } from "@/lib/trace-links";
import type { RecordsWriteBody as RecordWrite } from "@/generated/api/types.gen";

const pathOf = useEnvPathOf();
defineProps<{
  writes: readonly RecordWrite[];
  /** Key of each write (see `writeKeys`), in the order of `writes`. */
  keys: readonly string[];
  /** Key of the selected write; null when none is. */
  selected: string | null;
}>();
defineEmits<{ select: [key: string] }>();
</script>

<template>
  <Table size="dense" :class="CARD_TABLE" data-testid="record-history-table">
    <TableHeader :class="CARD_HEAD">
      <TableRow>
        <TableHead>Version</TableHead>
        <TableHead>Written at</TableHead>
        <TableHead>By</TableHead>
        <TableHead>Status</TableHead>
        <TableHead class="text-right">Open</TableHead>
      </TableRow>
    </TableHeader>
    <TableBody :class="CARD_BODY">
      <TableRow
        v-for="(w, i) in writes"
        :key="`${w.writtenAt}-${i}`"
        :class="[CARD_ROW, 'cursor-pointer']"
        :data-state="selected === keys[i] ? 'selected' : undefined"
        data-testid="record-write-row"
        :data-version="w.version ?? ''"
        :data-status="w.status ?? 'unknown'"
        @click="$emit('select', keys[i] ?? '')"
      >
        <TableCell
          :class="CARD_CELL"
          class="max-md:col-start-1 max-md:row-start-1"
        >
          <button
            type="button"
            class="font-mono text-[13px] tabular-nums outline-none hover:underline focus-visible:underline"
            :aria-pressed="selected === keys[i]"
            data-testid="write-version"
            @click.stop="$emit('select', keys[i] ?? '')"
          >
            {{ writtenVersion(w.version) ?? "no version" }}
          </button>
        </TableCell>
        <TableCell
          :class="[CARD_CELL, CARD_LABELLED]"
          class="text-muted-foreground max-md:col-start-1 max-md:row-start-2"
          data-label="Written"
          data-testid="write-time"
          >{{ formatDateTime(w.writtenAt) }}</TableCell
        >
        <TableCell
          :class="[CARD_CELL, CARD_LABELLED]"
          class="max-md:col-start-1 max-md:row-start-3"
          data-label="By"
          data-testid="write-writer"
          >{{ w.writer }}</TableCell
        >
        <TableCell
          :class="CARD_CELL"
          class="max-md:col-start-2 max-md:row-start-1 max-md:text-right"
        >
          <span
            v-if="w.status !== null"
            :class="[
              'inline-flex items-center gap-1',
              w.status === 'ok' ? 'text-success' : 'text-destructive',
            ]"
            data-testid="write-status"
          >
            <component
              :is="w.status === 'ok' ? CircleCheck : CircleX"
              class="size-3.5"
              aria-hidden="true"
            />
            {{ w.status }}
          </span>
        </TableCell>
        <TableCell
          :class="CARD_CELL"
          class="text-right max-md:col-start-2 max-md:row-start-2 max-md:row-span-2 max-md:self-end"
        >
          <button
            type="button"
            class="mr-3 text-xs text-primary underline-offset-2 outline-none hover:underline focus-visible:underline"
            data-testid="write-lineage"
            @click.stop="$emit('select', keys[i] ?? '')"
          >
            Lineage
          </button>
          <RouterLink
            v-if="w.span !== null"
            :to="spanTo(pathOf, w.span)"
            class="text-xs text-primary underline-offset-2 hover:underline"
            data-testid="write-span-link"
            @click.stop
            >Trace</RouterLink
          >
          <LedgerSeqLink
            v-if="w.span !== null"
            :seq="w.span.ledgerSeq"
            label="Ledger"
            testid="write-ledger-link"
            class="ml-2"
          />
        </TableCell>
      </TableRow>
    </TableBody>
  </Table>
</template>
