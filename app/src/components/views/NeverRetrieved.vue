<script setup lang="ts">
/**
 * The "Never retrieved" tab of Catalog: live chunks of the index that no agent retrieved in the
 * range, by document or by chunk. Renders one `NeverRetrieved` response; every figure, ratio and
 * status comes from the API. The tab links go in the `tabs` slot, the level switch and the range
 * on the right of the same toolbar. The documents level is a table from `md` and a card per document below it.
 */

import { computed } from "vue";
import { CircleHelp, PartyPopper } from "@lucide/vue";
import { appliedRangeText } from "@/lib/range";
import type { NeverRetrieved, NeverRetrievedLevel } from "#shared/data-views";
import DataFigure from "@/components/views/DataFigure.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import Panel from "@/components/views/Panel.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import StatusChip from "@/components/views/StatusChip.vue";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Badge } from "@/components/ui/badge";
import {
  documentName,
  documentNameClass,
  formatDateTime,
  formatRatio,
} from "@/lib/format";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";

const props = defineProps<{
  data: NeverRetrieved;
  /** Level asked for: it selects the switch, whatever the data holds while it loads. */
  level: NeverRetrievedLevel;
  hasNewer?: boolean;
  /** A page is on its way (the pagination shows it). */
  busy?: boolean;
}>();
defineEmits<{
  "update:level": [level: NeverRetrievedLevel];
  newer: [];
  older: [];
}>();
const content = computed(() => props.data.result.value);
const page = computed(() => content.value?.page ?? null);
const LEVELS: readonly NeverRetrievedLevel[] = ["documents", "chunks"];
</script>

<template>
  <div class="flex min-h-0 flex-1 flex-col" data-testid="never-retrieved">
    <Toolbar>
      <template #leading><slot name="tabs" /></template>
      <template #trailing>
        <div class="flex gap-1.5" data-testid="level-switch">
          <button
            v-for="l in LEVELS"
            :key="l"
            type="button"
            :class="[
              'rounded-md px-2.5 py-1 font-mono text-xs outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50',
              level === l
                ? 'bg-primary text-primary-foreground'
                : 'text-muted-foreground hover:text-foreground',
            ]"
            :aria-pressed="level === l"
            :data-testid="`level-${l}`"
            @click="$emit('update:level', l)"
          >
            {{ l }}
          </button>
        </div>
        <Badge variant="outline" data-testid="range-badge">{{
          appliedRangeText(data.range)
        }}</Badge>
      </template>
    </Toolbar>

    <Panel scroll>
      <DataFigure
        class="m-3"
        label="Never retrieved"
        :status="data.result.status"
        :reason="data.result.reason"
        :unlocked-by="data.result.unlockedBy"
        :docs-path="data.result.docsPath"
        definition="Live chunks with no retrieval of their chunk_id in the range: index minus consulted catalog."
        testid="figure-never"
      >
        <div v-if="content" class="flex flex-col gap-2">
          <p class="flex flex-wrap items-baseline gap-2">
            <span
              class="text-3xl font-semibold tabular-nums"
              data-testid="never-ratio"
              >{{ formatRatio(content.total.ratio) }}</span
            >
            <span class="text-sm text-muted-foreground tabular-nums"
              >{{ content.total.numerator }} /
              {{ content.total.denominator }}</span
            >
          </p>
          <dl
            class="flex flex-wrap items-center gap-x-5 gap-y-1 text-xs"
            data-testid="match-guard"
          >
            <div class="flex items-center gap-1.5">
              <dt class="text-muted-foreground">ids in index</dt>
              <dd
                :class="[
                  'tabular-nums',
                  content.guard.complete ? '' : 'text-warning',
                ]"
                data-testid="guard-match"
              >
                <strong>{{
                  content.guard.matchRate === null
                    ? "none retrieved"
                    : formatRatio(content.guard.matchRate.ratio)
                }}</strong>
              </dd>
            </div>
            <div class="flex items-center gap-1.5">
              <dt class="text-muted-foreground">retrieval calls with ids</dt>
              <dd
                :class="[
                  'tabular-nums',
                  content.guard.complete ? '' : 'text-warning',
                ]"
                data-testid="guard-s4"
              >
                <strong>{{
                  content.guard.s4Coverage === null
                    ? "unknown"
                    : formatRatio(content.guard.s4Coverage.ratio)
                }}</strong>
              </dd>
            </div>
            <InfoPopover
              label="the guard"
              :text="
                content.guard.matchRate === null
                  ? 'No chunk was retrieved in the range. The share of retrieval calls with ids is the rate of the whole environment, not of the range.'
                  : `${content.guard.matchRate.numerator} of ${content.guard.matchRate.denominator} retrieved ids exist in the index. The share of retrieval calls with ids is the rate of the whole environment, not of the range. Below 100 % the list may be too long.`
              "
            />
          </dl>
        </div>
      </DataFigure>

      <div
        v-if="page && page.items.length === 0"
        class="m-3 rounded-lg border border-dashed border-border bg-muted/20 p-8 text-center"
        data-testid="never-empty"
      >
        <PartyPopper class="mx-auto mb-3 size-6 text-muted-foreground" />
        <p class="text-sm font-medium">All retrieved</p>
      </div>

      <div v-else-if="page">
        <Table
          v-if="page.level === 'documents'"
          size="dense"
          :class="CARD_TABLE"
          data-testid="never-documents"
        >
          <TableHeader :class="CARD_HEAD">
            <TableRow>
              <TableHead>Document</TableHead>
              <TableHead class="text-right">Never</TableHead>
              <TableHead class="text-right">Live</TableHead>
              <TableHead>Since</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody :class="CARD_BODY">
            <TableRow
              v-for="d in page.items"
              :key="d.sourceId === null ? 'null' : `id:${d.sourceId}`"
              :class="[
                CARD_ROW,
                'max-md:grid-cols-1',
                d.sourceId === null ? 'bg-warning/5' : '',
              ]"
              data-testid="never-doc-row"
              :data-source-id="d.sourceId ?? 'unknown'"
            >
              <TableCell :class="CARD_CELL">
                <span
                  v-if="d.sourceId"
                  :class="[
                    documentNameClass(documentName(d.sourceTitle, d.sourceId)),
                    'max-md:block max-md:truncate',
                  ]"
                  :title="d.sourceId"
                  >{{ documentName(d.sourceTitle, d.sourceId).label }}</span
                >
                <span
                  v-else
                  class="flex items-center gap-2 text-sm"
                  data-testid="never-unknown-source"
                >
                  <CircleHelp class="size-4 text-warning" aria-hidden="true" />
                  Unknown source
                </span>
                <p
                  v-if="d.indexCount > 1"
                  class="text-xs text-muted-foreground"
                  data-testid="never-doc-indexes"
                >
                  in {{ d.indexCount }} indexes
                </p>
              </TableCell>
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                class="text-right tabular-nums max-md:text-sm"
                data-label="Never"
                ><StatusChip
                  v-if="d.fullyNeverRetrieved"
                  kind="never"
                  label="all"
                  class="mr-2"
                  data-testid="never-fully"
                /><strong>{{ d.neverRetrievedChunks }}</strong></TableCell
              >
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                class="text-right tabular-nums text-muted-foreground max-md:text-sm"
                data-label="Live"
                >{{ d.liveChunks }}</TableCell
              >
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                class="text-muted-foreground max-md:text-sm"
                data-label="Since"
                >{{ formatDateTime(d.inIndexSince) }}</TableCell
              >
            </TableRow>
          </TableBody>
        </Table>
        <Table v-else size="dense" data-testid="never-chunks">
          <TableHeader>
            <TableRow>
              <TableHead>Chunk id</TableHead>
              <TableHead>Index</TableHead>
              <TableHead>Source</TableHead>
              <TableHead>Version</TableHead>
              <TableHead>Since</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            <TableRow
              v-for="c in page.items"
              :key="c.chunkId"
              data-testid="never-chunk-row"
            >
              <TableCell class="font-mono text-[13px]">{{
                c.chunkId
              }}</TableCell>
              <TableCell class="font-mono text-xs">{{ c.indexName }}</TableCell>
              <TableCell>
                <span
                  v-if="c.sourceId"
                  :class="
                    documentNameClass(documentName(c.sourceTitle, c.sourceId))
                  "
                  :title="c.sourceId"
                  >{{ documentName(c.sourceTitle, c.sourceId).label }}</span
                >
                <span v-else class="text-sm text-muted-foreground"
                  >unknown</span
                >
              </TableCell>
              <TableCell class="font-mono text-xs">{{
                c.version ?? "none"
              }}</TableCell>
              <TableCell class="text-muted-foreground">{{
                formatDateTime(c.inIndexSince)
              }}</TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
    </Panel>
    <PaginationBar
      v-if="page && (hasNewer || page.nextCursor !== null)"
      class="shrink-0 border-t border-border bg-sidebar px-3 pt-2! pb-2"
      :busy="busy"
      :shown="page.items.length"
      :noun="page.level"
      :order="
        page.level === 'documents'
          ? 'most never retrieved first'
          : 'longest in the index first'
      "
      :has-newer="hasNewer === true"
      :has-older="page.nextCursor !== null"
      @newer="$emit('newer')"
      @older="$emit('older')"
    />
  </div>
</template>
