<script setup lang="ts">
/**
 * Records one by one: when each was last read, its last written version, who wrote it
 * and when. A record that was only written is a row, with no read. A table from `md`; a card below.
 */

import { RouterLink } from "vue-router";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import PaginationBar from "@/components/views/PaginationBar.vue";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime } from "@/lib/format";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import { writtenVersion } from "@/lib/turn-view";
import type { RecordVersionsPage } from "#shared/data-views";

const pathOf = useEnvPathOf();
defineProps<{
  page: RecordVersionsPage;
  /** Page above the current one exists. */
  hasNewer?: boolean;
  /** A page is on its way (the pagination shows it). */
  busy?: boolean;
}>();
defineEmits<{ newer: []; older: [] }>();
</script>

<template>
  <div class="rounded-lg border border-border bg-card">
    <Table :class="CARD_TABLE" data-testid="record-versions-table">
      <TableHeader :class="CARD_HEAD">
        <TableRow>
          <TableHead>Record</TableHead>
          <TableHead>Last read</TableHead>
          <TableHead>Last written</TableHead>
          <TableHead>Writer</TableHead>
          <TableHead>Written at</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody :class="CARD_BODY">
        <TableRow
          v-for="r in page.items"
          :key="`${r.source}\u0000${r.id}`"
          :class="CARD_ROW"
          data-testid="record-version-row"
          :data-record="r.sourceId"
        >
          <TableCell :class="CARD_CELL" class="max-md:col-span-2">
            <RouterLink
              :to="{
                path: pathOf('records/detail'),
                query: { source: r.source, id: r.id },
              }"
              class="font-mono text-[13px] break-all underline-offset-2 hover:underline"
              data-testid="record-version-id"
              >{{ r.source }} · {{ r.id }}</RouterLink
            >
            <RouterLink
              :to="{
                path: pathOf('pipelines'),
                query: { artifactKind: 'record', artifactRef: r.sourceId },
              }"
              class="ml-2 text-xs text-primary hover:underline"
              data-testid="record-pipelines-link"
              >Pipelines</RouterLink
            >
          </TableCell>
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-sm text-muted-foreground"
            data-label="Last read"
            data-testid="record-last-read"
            >{{
              r.lastReadAt === null ? "" : formatDateTime(r.lastReadAt)
            }}</TableCell
          >
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="tabular-nums"
            data-label="Last written"
            data-testid="record-last-written"
            >{{ writtenVersion(r.lastWrittenVersion) ?? "" }}</TableCell
          >
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-sm"
            data-label="Writer"
            data-testid="record-writer"
            >{{ r.writer ?? "" }}</TableCell
          >
          <TableCell
            :class="[CARD_CELL, CARD_LABELLED]"
            class="text-sm text-muted-foreground"
            data-label="Written at"
            data-testid="record-written-at"
            >{{
              r.lastWrittenAt === null ? "" : formatDateTime(r.lastWrittenAt)
            }}</TableCell
          >
        </TableRow>
      </TableBody>
    </Table>
    <PaginationBar
      v-if="page.nextCursor !== null || hasNewer"
      :busy="busy"
      class="border-t border-border px-4 pb-3"
      :shown="page.items.length"
      :has-newer="hasNewer ?? false"
      :has-older="page.nextCursor !== null"
      noun="records"
      order="latest activity first"
      @newer="$emit('newer')"
      @older="$emit('older')"
    />
  </div>
</template>
