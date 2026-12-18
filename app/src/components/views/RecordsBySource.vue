<script setup lang="ts">
/** Records view: renders one `RecordsRead` response (the records read and written, by data source). */
import { Database } from "@lucide/vue";
import { useMediaQuery } from "@vueuse/core";
import PaginationBar from "@/components/views/PaginationBar.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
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
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import type { AnalyticsRecordsRead as RecordsRead } from "@/generated/api/types.gen";

defineProps<{
  data: RecordsRead;
  /** Page above the current one exists (the cursor trail is the page's). */
  hasNewer?: boolean;
  /** A page is on its way (the pagination shows it). */
  busy?: boolean;
}>();
defineEmits<{ newer: []; older: [] }>();
/** The Sources region scrolls (and so needs the keyboard) only from `lg`. */
const scrolls = useMediaQuery("(min-width: 1024px)");
</script>

<template>
  <div class="flex min-w-0 flex-col" data-testid="records-view">
    <Panel>
      <template #header>
        <PanelHeader title="Sources" :count="data.items.length" />
      </template>

      <PanelEmpty
        v-if="data.items.length === 0 && !hasNewer"
        variant="centered"
        data-testid="records-empty"
      >
        <Database class="mx-auto mb-3 size-6 text-muted-foreground" />
        <p class="text-sm font-medium">No records</p>
      </PanelEmpty>

      <div
        v-else
        class="focus-visible:ring-ring/50 outline-none focus-visible:ring-[3px] focus-visible:ring-inset lg:max-h-56 lg:overflow-auto"
        :tabindex="scrolls ? 0 : undefined"
        :role="scrolls ? 'region' : undefined"
        :aria-label="scrolls ? 'Sources' : undefined"
      >
        <Table size="dense" :class="CARD_TABLE" data-testid="records-table">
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
      </div>
    </Panel>
    <PaginationBar
      v-if="data.nextCursor !== null || hasNewer"
      :busy="busy"
      docked
      :shown="data.items.length"
      :has-newer="hasNewer"
      :has-older="data.nextCursor !== null"
      noun="sources"
      order="most records first"
      @newer="$emit('newer')"
      @older="$emit('older')"
    />
  </div>
</template>
