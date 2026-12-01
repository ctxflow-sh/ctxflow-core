<script setup lang="ts">
/**
 * Consulted catalog: documents (C1 `source_id`) with their retrieved counts. A row
 * expands to its chunks. Retrievals with no declared source form one "Unattributed" group, which
 * the server lists after the attributed documents (last row of the last page); on the other pages
 * a one-line summary from `coverage` tells how many there are. "Retrieved" opens the conversations that
 * retrieved the document. A table from `md`; below it a card per document.
 */
import type { RouteLocationRaw } from "vue-router";
import { ChevronRight } from "@lucide/vue";
import type { CatalogChunk, DocumentsPage } from "#shared/catalog";
import { Badge } from "@/components/ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { displayName } from "#shared/display-name";
import { formatDateTime, versionLabel } from "@/lib/format";
import UnattributedNote from "@/components/views/UnattributedNote.vue";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";

type Doc = DocumentsPage["items"][number];

const props = defineProps<{
  page: DocumentsPage;
  /** Chunks of the document that is open, once loaded; `sourceId` null is the unknown bucket. */
  chunks: {
    sourceId: string | null;
    items: CatalogChunk[];
    hasMore?: boolean;
  } | null;
  /** A page of chunks is loading: "More chunks" is disabled meanwhile. */
  loadingMore?: boolean;
  /** Conversations list of the environment: the counts open it as `?document=`. */
  conversationsPath: string;
}>();

const emit = defineEmits<{
  /** A row was opened (the document) or closed (null): the parent loads the chunks. */
  expand: [doc: Doc | null];
  moreChunks: [];
}>();

const open = ref<string | null>(
  props.chunks === null ? null : (props.chunks.sourceId ?? "__unknown__"),
);

/** The unattributed bucket is on this page (the server lists it last, on the last page). */
const hasBucket = computed(() =>
  props.page.items.some((d) => d.sourceId === null),
);

/** Row key of a document; the unknown bucket has no source id. */
/** The visible name of a document: its declared title, else its `source_id`. */
function nameOf(d: Doc) {
  return displayName({
    kind: "document",
    sdkTitle: d.sourceTitle,
    sourceId: d.sourceId,
  });
}

function keyOf(d: Doc): string {
  return d.sourceId ?? "__unknown__";
}

/** Toggles the chunks of a document. */
function toggle(d: Doc): void {
  const closing = open.value === keyOf(d);
  open.value = closing ? null : keyOf(d);
  emit("expand", closing ? null : d);
}

/** Conversations that retrieved the document; null for the unknown bucket (it names no document). */
function conversationsOf(d: Doc): RouteLocationRaw | null {
  return d.sourceId === null
    ? null
    : { path: props.conversationsPath, query: { document: d.sourceId } };
}
</script>

<template>
  <div class="flex flex-col gap-4">
    <div
      v-if="!hasBucket && page.coverage.withoutSource > 0"
      class="rounded-lg border border-border bg-warning/5 px-4 py-3"
      data-testid="catalog-unattributed-summary"
    >
      <UnattributedNote
        :count="page.coverage.withoutSource"
        :retrieved="page.coverage.retrieved"
        listed-last
      />
    </div>

    <div class="rounded-lg border border-border bg-card">
      <Table :class="CARD_TABLE" data-testid="catalog-table">
        <TableHeader :class="CARD_HEAD">
          <TableRow>
            <TableHead class="w-8" />
            <TableHead>Document</TableHead>
            <TableHead class="text-right">Chunks</TableHead>
            <TableHead class="text-right">Retrieved</TableHead>
            <TableHead>Versions</TableHead>
            <TableHead>Last retrieved</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody :class="CARD_BODY">
          <template v-for="d in page.items" :key="keyOf(d)">
            <TableRow
              v-if="d.sourceId === null"
              class="bg-warning/5 hover:bg-warning/5 max-md:block"
              data-testid="catalog-unattributed-group"
            >
              <th
                scope="rowgroup"
                :colspan="6"
                class="px-2 py-3 text-left align-middle font-normal max-md:block max-md:px-4"
              >
                <UnattributedNote
                  :count="d.retrieved"
                  :retrieved="page.coverage.retrieved"
                />
              </th>
            </TableRow>
            <TableRow
              class="cursor-pointer"
              :class="[
                CARD_ROW,
                'max-md:grid-cols-[auto_minmax(0,1fr)]',
                d.sourceId === null ? 'bg-warning/5' : '',
              ]"
              data-testid="catalog-doc-row"
              :data-source-id="d.sourceId ?? 'unknown'"
              @click="toggle(d)"
            >
              <TableCell :class="CARD_CELL">
                <button
                  type="button"
                  class="grid size-6 place-items-center rounded hover:bg-accent"
                  :aria-expanded="open === keyOf(d)"
                  :aria-label="`Toggle chunks of ${d.sourceId ?? 'unattributed retrievals'}`"
                  data-testid="catalog-toggle"
                  @click.stop="toggle(d)"
                >
                  <ChevronRight
                    :class="[
                      'size-4 transition-transform',
                      open === keyOf(d) ? 'rotate-90' : '',
                    ]"
                  />
                </button>
              </TableCell>
              <TableCell :class="CARD_CELL" class="max-md:truncate">
                <span
                  v-if="d.sourceId"
                  :class="
                    nameOf(d).origin === 'derived'
                      ? 'font-mono text-[13px]'
                      : 'text-sm'
                  "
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
                data-label="Retrieved"
                data-testid="cell-retrieved"
              >
                <NuxtLink
                  v-if="conversationsOf(d)"
                  :to="conversationsOf(d) ?? ''"
                  class="text-primary underline-offset-2 hover:underline"
                  title="Conversations that retrieved this document"
                  :aria-label="`${d.retrieved} retrievals: conversations that retrieved ${d.sourceId}`"
                  data-testid="link-retrieved"
                  @click.stop
                  >{{ d.retrieved }}</NuxtLink
                >
                <template v-else>{{ d.retrieved }}</template>
                <span class="ml-1 text-xs text-muted-foreground"
                  >in {{ d.turns }} turns</span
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
            <TableRow
              v-if="open === keyOf(d)"
              class="bg-muted/30 hover:bg-muted/30 max-md:block"
              data-testid="catalog-chunks"
            >
              <TableCell class="max-md:hidden" />
              <TableCell :colspan="5" class="py-3 max-md:block max-md:px-4">
                <template v-if="chunks && chunks.sourceId === d.sourceId">
                  <p
                    v-if="chunks.items.length === 0"
                    class="text-sm text-muted-foreground"
                  >
                    No chunks in the range.
                  </p>
                  <p
                    v-if="chunks.items.length > 0"
                    class="mb-2 text-xs text-muted-foreground"
                    data-testid="catalog-chunks-caption"
                  >
                    {{ chunks.items.length }}
                    {{ chunks.items.length === 1 ? "chunk" : "chunks" }} of
                    <code class="font-mono">{{
                      d.sourceId ?? "unattributed retrievals"
                    }}</code>: chunk id, times retrieved, version.
                  </p>
                  <ul
                    v-if="chunks.items.length > 0"
                    class="flex flex-col divide-y divide-border rounded-md border border-border bg-card"
                  >
                    <li
                      v-for="c in chunks.items"
                      :key="c.itemRef"
                      class="grid grid-cols-[minmax(0,1fr)_auto_auto] items-center gap-6 px-3 py-2 text-sm"
                      data-testid="catalog-chunk-row"
                    >
                      <code class="truncate font-mono text-[13px]">{{
                        c.itemRef
                      }}</code>
                      <span class="tabular-nums"
                        >{{ c.retrieved }} retrieved</span
                      >
                      <span class="font-mono text-xs text-muted-foreground">{{
                        c.versions[0]
                      }}</span>
                    </li>
                  </ul>
                  <button
                    v-if="chunks.hasMore"
                    type="button"
                    class="mt-2 text-sm text-primary hover:underline disabled:opacity-50"
                    :disabled="loadingMore"
                    data-testid="catalog-chunks-more"
                    @click="$emit('moreChunks')"
                  >
                    More chunks
                  </button>
                </template>
                <p
                  v-else
                  class="text-sm text-muted-foreground"
                  data-testid="catalog-chunks-loading"
                >
                  Loading chunks...
                </p>
              </TableCell>
            </TableRow>
          </template>
        </TableBody>
      </Table>
    </div>
    <p class="text-xs text-muted-foreground">
      Retrieved opens the conversations that retrieved the document. A chunk
      counts once per turn.
    </p>
  </div>
</template>
