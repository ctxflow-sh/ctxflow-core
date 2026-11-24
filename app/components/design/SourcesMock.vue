<script setup lang="ts">
/** Mockup of the Sources view: renders one `SourceFreshness` response. */
import { CircleAlert, FolderSync } from "@lucide/vue";
import DataFigure from "@/components/design/DataFigure.vue";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import { Badge } from "@/components/ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime, shortHash } from "@/lib/format";
import type { Figure } from "@/design/data-views";
import type { SourceFreshness, SourcesTotals } from "@/design/sources";

const props = defineProps<{ data: SourceFreshness }>();

const TOTALS: { key: keyof SourcesTotals; label: string; hint: string }[] = [
  { key: "observed", label: "Sources observed", hint: "Any time" },
  { key: "changedInRange", label: "Changed in the range", hint: "Not resyncs" },
  {
    key: "deletedStillIndexed",
    label: "Deleted, still in the index",
    hint: "Needs cleanup",
  },
  {
    key: "indexBehind",
    label: "Index behind the source",
    hint: "Source changed, index has the old version",
  },
];

const hasRows = computed(() => props.data.items.length > 0);
const sourceMissing = computed(
  () => props.data.totals.observed.status === "unavailable",
);

function fig(k: keyof SourcesTotals): Figure<number> {
  return props.data.totals[k];
}
</script>

<template>
  <div class="flex flex-col gap-4" data-testid="sources-view">
    <div
      class="flex flex-wrap items-center gap-2 text-xs text-muted-foreground"
    >
      <Badge variant="outline" data-testid="range-badge">{{
        data.range.label
      }}</Badge>
      <span
        >Order: deleted with live chunks, then index behind, then last change,
        newest first.</span
      >
    </div>

    <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
      <DataFigure
        v-for="t in TOTALS"
        :key="t.key"
        :label="t.label"
        :status="fig(t.key).status"
        :reason="fig(t.key).reason"
        :unlocked-by="fig(t.key).unlockedBy"
        :docs-path="fig(t.key).docsPath"
        :definition="t.hint"
        :testid="`total-${t.key}`"
      >
        <p
          :class="[
            'text-3xl font-semibold tabular-nums',
            (t.key === 'deletedStillIndexed' || t.key === 'indexBehind') &&
            (fig(t.key).value ?? 0) > 0
              ? 'text-warning'
              : '',
          ]"
          data-testid="total-value"
        >
          {{ fig(t.key).value }}
        </p>
      </DataFigure>
    </div>

    <div
      v-if="!hasRows && !sourceMissing"
      class="rounded-lg border border-dashed border-border bg-muted/20 p-8 text-center"
      data-testid="sources-empty"
    >
      <FolderSync class="mx-auto mb-3 size-6 text-muted-foreground" />
      <p class="text-sm font-medium">No source observed yet</p>
      <p class="mx-auto mt-1 max-w-md text-sm text-muted-foreground">
        The source observer is connected but has not reported a source. It sends
        an initial baseline per source when it starts.
      </p>
    </div>

    <div
      v-else-if="sourceMissing"
      class="rounded-lg border border-dashed border-warning/50 bg-warning/5 p-4 text-sm"
      data-testid="sources-na"
    >
      <p class="font-medium">The list of sources is not available</p>
      <p class="mt-1 text-muted-foreground">
        {{ data.totals.observed.reason }}
        <DocLinkedText :text="data.totals.observed.unlockedBy ?? ''" />
      </p>
    </div>

    <div v-else class="rounded-lg border border-border bg-card">
      <Table data-testid="sources-table">
        <TableHeader>
          <TableRow>
            <TableHead>Source</TableHead>
            <TableHead>Version</TableHead>
            <TableHead>Level</TableHead>
            <TableHead>Op</TableHead>
            <TableHead>Changed</TableHead>
            <TableHead class="text-right">Live chunks</TableHead>
            <TableHead>Index has current</TableHead>
            <TableHead>Flag</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow
            v-for="r in data.items"
            :key="`${r.sourceName}/${r.sourceId}`"
            :class="r.deletedStillIndexed.value ? 'bg-destructive/5' : ''"
            data-testid="source-row"
            :data-source-id="r.sourceId"
            :data-level="r.level"
          >
            <TableCell>
              <span class="block font-mono text-[13px]">{{ r.sourceId }}</span>
              <span class="text-xs text-muted-foreground">{{
                r.sourceName
              }}</span>
            </TableCell>
            <TableCell>
              <span
                class="font-mono text-xs"
                :title="r.version"
                data-testid="cell-version"
                >{{
                  r.hash !== null ? shortHash(r.hash) : r.version.slice(0, 22)
                }}</span
              >
              <span
                v-if="r.hash === null"
                class="block text-xs text-muted-foreground"
                >no content hash</span
              >
            </TableCell>
            <TableCell
              ><Badge variant="outline" class="font-mono">{{
                r.level
              }}</Badge></TableCell
            >
            <TableCell class="font-mono text-xs">{{ r.op }}</TableCell>
            <TableCell data-testid="cell-changed">
              <template v-if="r.lastChangedAt">{{
                formatDateTime(r.lastChangedAt)
              }}</template>
              <span v-else class="text-xs text-muted-foreground"
                >first observed at {{ formatDateTime(r.firstObservedAt) }}</span
              >
            </TableCell>
            <TableCell
              class="text-right tabular-nums"
              data-testid="cell-chunks"
            >
              <template v-if="r.liveChunks.value !== null">{{
                r.liveChunks.value
              }}</template>
              <span v-else class="font-mono text-xs text-muted-foreground"
                >n/a</span
              >
            </TableCell>
            <TableCell data-testid="cell-current">
              <template v-if="r.indexUpToDate.value !== null">
                <span
                  :class="
                    r.indexUpToDate.value ? 'text-success' : 'text-warning'
                  "
                  >{{ r.indexUpToDate.value ? "yes" : "behind" }}</span
                >
              </template>
              <span
                v-else-if="r.level === 'N1' && r.indexUpToDate.unlockedBy"
                class="font-mono text-xs text-muted-foreground"
                :title="r.indexUpToDate.reason"
                data-testid="cell-needs-n2"
                >n/a · needs N2</span
              >
              <span v-else class="font-mono text-xs text-muted-foreground"
                >n/a</span
              >
            </TableCell>
            <TableCell>
              <Badge
                v-if="r.deletedStillIndexed.value"
                variant="outline"
                class="border-destructive/50 text-destructive"
                data-testid="flag-deleted-indexed"
                ><CircleAlert />deleted in source, still in index</Badge
              >
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
      <p
        v-if="data.nextCursor"
        class="border-t border-border px-4 py-2 text-xs text-muted-foreground"
        data-testid="sources-more"
      >
        Page 1 of {{ data.totals.observed.value }} sources ·
        <span class="text-primary">Next page</span> (cursor).
      </p>
    </div>
    <p
      v-if="
        data.items.some(
          (r) => r.indexUpToDate.reason !== null && r.level === 'N1',
        )
      "
      class="text-xs text-muted-foreground"
      data-testid="sources-n1-note"
    >
      N1 sources show a version but no hash: whether the index has the current
      content is not known. Needs a source observer at N2.
    </p>
    <p
      v-if="
        data.items.length > 0 &&
        data.items[0]?.liveChunks.status === 'unavailable'
      "
      class="text-xs text-muted-foreground"
      data-testid="sources-s9-note"
    >
      Index columns need the index observer:
      <DocLinkedText :text="data.items[0]?.liveChunks.unlockedBy ?? ''" />.
    </p>
  </div>
</template>
