<script setup lang="ts">
/**
 * Consulted catalog: documents (C1 `source_id`) with retrieved / used / assessed counts. A row
 * expands to its chunks. Retrievals with no declared source form one "Unattributed" group, always
 * listed after the attributed documents. "Retrieved" and "Used" open the conversations that
 * retrieved the document.
 */
import type { RouteLocationRaw } from "vue-router";
import { ChevronRight, CircleHelp } from "@lucide/vue";
import type { CatalogChunk, DocumentsPage } from "#shared/catalog";
import UnavailableBanner, {
  type MissingSignal,
} from "@/components/views/UnavailableBanner.vue";
import { Badge } from "@/components/ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime } from "@/lib/format";
import { DOCS } from "#shared/docs";

type Doc = DocumentsPage["items"][number];

const props = defineProps<{
  page: DocumentsPage;
  /** Chunks of the document that is open, once loaded; `sourceId` null is the unknown bucket. */
  chunks: {
    sourceId: string | null;
    items: CatalogChunk[];
    hasMore?: boolean;
  } | null;
  /** Signals missing for the usage columns; empty when S7 is present. */
  missingUsage: MissingSignal[];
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
const usageOn = computed(() => props.missingUsage.length === 0);
const withoutSourcePct = computed(() =>
  Math.round(
    (props.page.coverage.withoutSource / props.page.coverage.retrieved) * 100,
  ),
);

/** Attributed documents first (server order kept), the unattributed group last. */
const rows = computed(() => [
  ...props.page.items.filter((d) => d.sourceId !== null),
  ...props.page.items.filter((d) => d.sourceId === null),
]);

/** Row key of a document; the unknown bucket has no source id. */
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

/** `used / assessed` as a percentage; null when nothing was assessed (never 0 %). */
function usedPct(c: { used: number; assessed: number }): string | null {
  return c.assessed === 0
    ? null
    : `${Math.round((c.used / c.assessed) * 100)} %`;
}
</script>

<template>
  <div class="flex flex-col gap-4">
    <UnavailableBanner
      v-if="!usageOn"
      what="Used and assessed counts"
      :missing="missingUsage"
      testid="unavailable-catalog-usage"
    />

    <div class="rounded-lg border border-border bg-card">
      <Table data-testid="catalog-table">
        <TableHeader>
          <TableRow>
            <TableHead class="w-8" />
            <TableHead>Document</TableHead>
            <TableHead class="text-right">Chunks</TableHead>
            <TableHead class="text-right">Retrieved</TableHead>
            <TableHead v-if="usageOn" class="text-right">Assessed</TableHead>
            <TableHead v-if="usageOn" class="text-right">Used</TableHead>
            <TableHead>Versions</TableHead>
            <TableHead>Last retrieved</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <template v-for="d in rows" :key="keyOf(d)">
            <TableRow
              v-if="d.sourceId === null"
              class="bg-warning/5 hover:bg-warning/5"
              data-testid="catalog-unattributed-group"
            >
              <TableCell :colspan="usageOn ? 8 : 6" class="py-3">
                <div class="flex items-start gap-2 text-sm">
                  <CircleHelp
                    class="mt-0.5 size-4 shrink-0 text-warning"
                    aria-hidden="true"
                  />
                  <p>
                    <strong class="font-medium">Unattributed</strong>:
                    <strong
                      class="tabular-nums"
                      data-testid="catalog-unattributed-count"
                      >{{ d.retrieved }}</strong
                    >
                    of
                    <strong class="tabular-nums">{{
                      page.coverage.retrieved
                    }}</strong>
                    retrievals ({{ withoutSourcePct }} %) declare no source.
                    <span class="text-muted-foreground"
                      >Re-ingest with ctxflow-otel ingestion to attribute them
                      (<NuxtLink
                        :to="DOCS.ingestion"
                        target="_blank"
                        class="underline underline-offset-2 hover:text-primary"
                        data-testid="catalog-unattributed-guide"
                        >guide</NuxtLink
                      >).</span
                    >
                  </p>
                </div>
              </TableCell>
            </TableRow>
            <TableRow
              class="cursor-pointer"
              :class="d.sourceId === null ? 'bg-warning/5' : ''"
              data-testid="catalog-doc-row"
              :data-source-id="d.sourceId ?? 'unknown'"
              @click="toggle(d)"
            >
              <TableCell>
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
              <TableCell>
                <span v-if="d.sourceId" class="font-mono text-[13px]">{{
                  d.sourceId
                }}</span>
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
              <TableCell class="text-right tabular-nums">{{
                d.chunks
              }}</TableCell>
              <TableCell
                class="text-right tabular-nums"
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
                v-if="usageOn"
                class="text-right tabular-nums"
                data-testid="cell-assessed"
              >
                <template v-if="d.assessed > 0">{{ d.assessed }}</template>
                <span v-else class="text-xs text-muted-foreground"
                  >not assessed</span
                >
              </TableCell>
              <TableCell
                v-if="usageOn"
                class="text-right"
                data-testid="cell-used"
              >
                <template v-if="d.assessed > 0">
                  <NuxtLink
                    v-if="conversationsOf(d)"
                    :to="conversationsOf(d) ?? ''"
                    class="tabular-nums text-primary underline-offset-2 hover:underline"
                    title="Conversations that retrieved this document (not only those that used it)"
                    :aria-label="`${d.used} used: conversations that retrieved ${d.sourceId}`"
                    data-testid="link-used"
                    @click.stop
                    >{{ d.used }}</NuxtLink
                  >
                  <span v-else class="tabular-nums">{{ d.used }}</span>
                  <span
                    class="ml-1 text-xs text-muted-foreground tabular-nums"
                    title="Share of the assessed retrievals where overlap was detected"
                    >({{ usedPct(d) }})</span
                  >
                </template>
                <span v-else class="text-xs text-muted-foreground">n/a</span>
              </TableCell>
              <TableCell>
                <span v-if="d.versions[0]" class="font-mono text-xs">{{
                  d.versions[0]
                }}</span>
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
              <TableCell class="text-muted-foreground">{{
                formatDateTime(d.lastRetrievedAt)
              }}</TableCell>
            </TableRow>
            <TableRow
              v-if="open === keyOf(d)"
              class="bg-muted/30 hover:bg-muted/30"
              data-testid="catalog-chunks"
            >
              <TableCell />
              <TableCell :colspan="usageOn ? 7 : 5" class="py-3">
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
                    }}</code>: chunk id, times retrieved<template
                      v-if="usageOn"
                    >
                      , times used of times assessed</template
                    >, version.
                  </p>
                  <ul
                    v-if="chunks.items.length > 0"
                    class="flex flex-col divide-y divide-border rounded-md border border-border bg-card"
                  >
                    <li
                      v-for="c in chunks.items"
                      :key="c.itemRef"
                      class="grid grid-cols-[minmax(0,1fr)_auto_auto_auto] items-center gap-6 px-3 py-2 text-sm"
                      data-testid="catalog-chunk-row"
                    >
                      <code class="truncate font-mono text-[13px]">{{
                        c.itemRef
                      }}</code>
                      <span class="tabular-nums"
                        >{{ c.retrieved }} retrieved</span
                      >
                      <span
                        v-if="usageOn"
                        class="tabular-nums text-muted-foreground"
                      >
                        {{ c.used }} used of {{ c.assessed }} assessed ·
                        {{ usedPct(c) ?? "not assessed" }}
                      </span>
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
    <p v-if="usageOn" class="text-xs text-muted-foreground">
      Used = the answer shares text with the chunk. Retrieved and Used open the
      conversations that retrieved the document. A chunk counts once per turn.
      Rates show only where at least one retrieval was assessed.
    </p>
  </div>
</template>
