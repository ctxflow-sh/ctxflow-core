<script setup lang="ts">
/** Records view: renders one `RecordsRead` response (the records read and written, by data source). */
import { Database } from "@lucide/vue";
import { appliedRangeText } from "@/lib/range";
import PaginationBar from "@/components/views/PaginationBar.vue";
import { Badge } from "@/components/ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import type { RecordsRead } from "#shared/data-views";

defineProps<{
  data: RecordsRead;
  /** Page above the current one exists (the cursor trail is the page's). */
  hasNewer?: boolean;
  /** A page is on its way (the pagination shows it). */
  busy?: boolean;
}>();
defineEmits<{ newer: []; older: [] }>();
</script>

<template>
  <div class="flex flex-col gap-4" data-testid="records-view">
    <div
      class="flex flex-wrap items-center gap-2 text-xs text-muted-foreground"
    >
      <Badge variant="outline" data-testid="range-badge">{{
        appliedRangeText(data.range)
      }}</Badge>
    </div>

    <div
      v-if="data.items.length === 0 && !hasNewer"
      class="rounded-lg border border-dashed border-border bg-muted/20 p-8 text-center"
      data-testid="records-empty"
    >
      <Database class="mx-auto mb-3 size-6 text-muted-foreground" />
      <p class="text-sm font-medium">No records</p>
    </div>

    <div v-else class="rounded-lg border border-border bg-card">
      <Table :class="CARD_TABLE" data-testid="records-table">
        <TableHeader :class="CARD_HEAD">
          <TableRow>
            <TableHead>Source</TableHead>
            <TableHead class="text-right">Read</TableHead>
            <TableHead class="text-right">Written</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody :class="CARD_BODY">
          <TableRow
            v-for="r in data.items"
            :key="r.dataSource"
            :class="CARD_ROW"
            data-testid="record-source-row"
            :data-source="r.dataSource"
          >
            <TableCell :class="CARD_CELL">
              <span
                class="font-medium max-md:block max-md:truncate"
                :title="r.dataSource"
                data-testid="cell-data-source"
                >{{ r.dataSource }}</span
              >
            </TableCell>
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="text-right tabular-nums"
              data-label="Read"
              data-testid="cell-records"
              >{{ r.records }}</TableCell
            >
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="text-right tabular-nums"
              data-label="Written"
              data-testid="cell-written"
              >{{ r.written }}</TableCell
            >
          </TableRow>
        </TableBody>
      </Table>
      <PaginationBar
        v-if="data.nextCursor !== null || hasNewer"
        :busy="busy"
        class="border-t border-border px-4 pb-3"
        :shown="data.items.length"
        :has-newer="hasNewer"
        :has-older="data.nextCursor !== null"
        noun="sources"
        order="most records first"
        @newer="$emit('newer')"
        @older="$emit('older')"
      />
    </div>
  </div>
</template>
