<script setup lang="ts">
/**
 * Consulted catalog: documents (by declared `source_id`) with their retrieved counts. A row
 * is selectable: the page opens its chunks and versions in a panel. Retrievals with no declared source form one "Unattributed" group, which
 * the server lists after the attributed documents (last row of the last page); on the other pages
 * a one-line summary from `coverage` tells how many there are. "Retrieved" opens the conversations that
 * retrieved the document. A table from `md`; below it a card per document.
 */

import { RouterLink } from "vue-router";
import type { RouteLocationRaw } from "vue-router";
import { ChevronRight } from "@lucide/vue";
import { computed } from "vue";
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
  documentName,
  documentNameClass,
  formatDateTime,
  plural,
  versionLabel,
} from "@/lib/format";
import {
  docKey,
  documentConversationsTo,
  type CatalogDoc,
} from "@/lib/catalog-doc";
import UnattributedNote from "@/components/views/UnattributedNote.vue";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import type { AnalyticsCatalogDocumentsBody as DocumentsPage } from "@/generated/api/types.gen";

const props = defineProps<{
  page: DocumentsPage;
  /** `doc` query value (see `docKey`) of the selected document; null when none is. */
  selected: string | null;
  /** Conversations list of the environment: the counts open it as `?document=`. */
  conversationsPath: string;
  /** The range params of the URL: the list opens on the same range. */
  range: Record<string, string>;
}>();

defineEmits<{
  /** A row was chosen: the page opens the document in its panel. */
  select: [doc: CatalogDoc];
}>();

/** The unattributed bucket is on this page (the server lists it last, on the last page). */
const hasBucket = computed(() =>
  props.page.items.some((d) => d.sourceId === null),
);

/** The visible name of a document row. */
const nameOf = (d: CatalogDoc) => documentName(d.sourceTitle, d.sourceId);

/** Conversations that retrieved the document; null for the unknown bucket (it names no document). */
function conversationsOf(d: CatalogDoc): RouteLocationRaw | null {
  return d.sourceId === null
    ? null
    : documentConversationsTo(props.conversationsPath, d.sourceId, props.range);
}
</script>

<template>
  <div class="flex flex-col">
    <div
      v-if="!hasBucket && page.coverage.withoutSource > 0"
      class="border-b border-border bg-warning/5 px-3 py-2"
      data-testid="catalog-unattributed-summary"
    >
      <UnattributedNote
        :count="page.coverage.withoutSource"
        :retrieved="page.coverage.retrieved"
        listed-last
      />
    </div>

    <div>
      <Table size="dense" :class="CARD_TABLE" data-testid="catalog-table">
        <TableHeader :class="CARD_HEAD">
          <TableRow>
            <TableHead class="w-8" />
            <TableHead>Document</TableHead>
            <TableHead class="text-right">Chunks</TableHead>
            <TableHead class="text-right">Chunks retrieved</TableHead>
            <TableHead>Versions</TableHead>
            <TableHead>Last retrieved</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody :class="CARD_BODY">
          <template v-for="d in page.items" :key="docKey(d)">
            <TableRow
              v-if="d.sourceId === null"
              class="bg-warning/5 hover:bg-warning/5 max-md:block"
              data-testid="catalog-unattributed-group"
            >
              <th
                scope="rowgroup"
                :colspan="6"
                class="px-3 py-2 text-left align-middle font-normal max-md:block max-md:px-4"
              >
                <UnattributedNote
                  :count="d.retrieved"
                  :retrieved="page.coverage.retrieved"
                />
              </th>
            </TableRow>
            <TableRow
              class="cursor-pointer"
              :data-state="selected === docKey(d) ? 'selected' : undefined"
              :class="[
                CARD_ROW,
                'max-md:grid-cols-[auto_minmax(0,1fr)]',
                d.sourceId === null ? 'bg-warning/5' : '',
              ]"
              data-testid="catalog-doc-row"
              :data-source-id="d.sourceId ?? 'unknown'"
              @click="$emit('select', d)"
            >
              <TableCell :class="CARD_CELL">
                <button
                  type="button"
                  class="grid size-6 place-items-center rounded hover:bg-accent"
                  :aria-pressed="selected === docKey(d)"
                  :aria-label="`Open ${d.sourceId ?? 'unattributed retrievals'}`"
                  data-testid="catalog-toggle"
                  @click.stop="$emit('select', d)"
                >
                  <ChevronRight class="size-4" />
                </button>
              </TableCell>
              <TableCell :class="CARD_CELL" class="max-md:truncate">
                <span
                  v-if="d.sourceId"
                  :class="documentNameClass(nameOf(d))"
                  :title="d.sourceId"
                  >{{ nameOf(d).label }}</span
                >
                <span
                  v-else
                  class="flex items-center gap-2 text-sm"
                  data-testid="catalog-unknown-bucket"
                >
                  Unattributed
                  <Badge
                    variant="outline"
                    class="border-warning/50 text-warning"
                    >no source</Badge
                  >
                </span>
              </TableCell>
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                class="text-right tabular-nums max-md:col-start-2 max-md:text-sm"
                data-label="Chunks"
                >{{ d.chunks }}</TableCell
              >
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                class="text-right tabular-nums max-md:col-start-2 max-md:text-sm"
                data-label="Chunks retrieved"
                data-testid="cell-retrieved"
              >
                <RouterLink
                  v-if="conversationsOf(d)"
                  :to="conversationsOf(d) ?? ''"
                  class="inline-block min-h-6 min-w-6 text-right leading-6 text-primary underline underline-offset-2"
                  title="Conversations that retrieved this document"
                  :aria-label="`${d.retrieved} retrievals: conversations that retrieved ${d.sourceId}`"
                  data-testid="link-retrieved"
                  @click.stop
                  >{{ d.retrieved }}</RouterLink
                >
                <template v-else>{{ d.retrieved }}</template>
                <span class="ml-1 text-xs text-muted-foreground"
                  >in {{ plural(d.turns, "turn") }}</span
                >
              </TableCell>
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                class="max-md:col-start-2 max-md:text-sm"
                data-label="Versions"
                data-testid="cell-versions"
              >
                <span
                  v-if="d.versions[0]"
                  class="text-xs"
                  :title="d.versions[0]"
                  >{{
                    versionLabel(
                      d.versions[0],
                      d.versionFacts[0] ?? null,
                      d.versionsLookedUp,
                    )
                  }}</span
                >
                <span
                  v-if="d.versionsCount > 1"
                  class="ml-1 text-xs text-muted-foreground"
                  >+{{ d.versionsCount - 1 }} earlier</span
                >
                <span
                  v-if="d.versionsCount === 0"
                  class="text-xs text-muted-foreground"
                  >none declared</span
                >
              </TableCell>
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                class="text-muted-foreground max-md:col-start-2 max-md:text-sm"
                data-label="Last retrieved"
                >{{ formatDateTime(d.lastRetrievedAt) }}</TableCell
              >
            </TableRow>
          </template>
        </TableBody>
      </Table>
    </div>
    <p class="px-3 py-2 text-xs text-muted-foreground">
      Chunks retrieved opens the conversations that retrieved the document. A
      chunk counts once per turn.
    </p>
  </div>
</template>
