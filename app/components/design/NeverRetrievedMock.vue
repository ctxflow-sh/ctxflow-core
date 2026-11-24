<script setup lang="ts">
/** Mockup of the "Never retrieved" tab of Catalog: renders one `NeverRetrieved` response. */
import { CircleHelp, PartyPopper } from "@lucide/vue";
import DataFigure from "@/components/design/DataFigure.vue";
import { Badge } from "@/components/ui/badge";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime, formatRatio } from "@/lib/format";
import type { NeverRetrieved } from "@/design/never-retrieved";

const props = defineProps<{ data: NeverRetrieved }>();
const content = computed(() => props.data.result.value);
const page = computed(() => content.value?.page ?? null);
const tab = computed(() => page.value?.level ?? "documents");
</script>

<template>
  <div class="flex flex-col gap-4" data-testid="never-retrieved">
    <div class="flex flex-wrap items-center gap-3">
      <div class="flex gap-1.5" data-testid="catalog-tabs">
        <span
          class="rounded-md border border-border px-2.5 py-1 font-mono text-xs text-muted-foreground"
          data-testid="tab-consulted"
          >Consulted</span
        >
        <span
          class="rounded-md border border-primary bg-accent px-2.5 py-1 font-mono text-xs text-accent-foreground"
          aria-current="page"
          data-testid="tab-never-retrieved"
          >Never retrieved</span
        >
      </div>
      <div class="flex gap-1.5" data-testid="level-switch">
        <span
          :class="[
            'rounded-md px-2.5 py-1 font-mono text-xs',
            tab === 'documents'
              ? 'bg-primary text-primary-foreground'
              : 'text-muted-foreground',
          ]"
          >documents</span
        >
        <span
          :class="[
            'rounded-md px-2.5 py-1 font-mono text-xs',
            tab === 'chunks'
              ? 'bg-primary text-primary-foreground'
              : 'text-muted-foreground',
          ]"
          >chunks</span
        >
      </div>
      <Badge variant="outline" data-testid="range-badge">{{
        data.range.label
      }}</Badge>
    </div>

    <DataFigure
      label="Live chunks that no agent retrieved"
      :status="data.result.status"
      :reason="data.result.reason"
      :unlocked-by="data.result.unlockedBy"
      :docs-path="data.result.docsPath"
      definition="Chunks alive in the index at some instant of the range with no retrieval of their chunk_id in the range. Index minus consulted catalog."
      testid="figure-never"
    >
      <div v-if="content" class="flex flex-col gap-3">
        <p class="flex flex-wrap items-baseline gap-2">
          <span
            class="text-3xl font-semibold tabular-nums"
            data-testid="never-ratio"
            >{{ formatRatio(content.total.ratio) }}</span
          >
          <span class="text-sm text-muted-foreground tabular-nums"
            ><strong class="text-foreground">{{
              content.total.numerator
            }}</strong>
            of
            <strong class="text-foreground">{{
              content.total.denominator
            }}</strong>
            live chunks</span
          >
        </p>
        <dl
          class="grid gap-x-8 gap-y-1 text-xs sm:grid-cols-2"
          data-testid="match-guard"
        >
          <div class="flex justify-between gap-3">
            <dt class="text-muted-foreground">
              Retrieved ids found in the index
            </dt>
            <dd class="tabular-nums" data-testid="guard-match">
              <strong>{{ formatRatio(content.guard.matchRate.ratio) }}</strong>
              · {{ content.guard.matchRate.numerator }} of
              {{ content.guard.matchRate.denominator }}
            </dd>
          </div>
          <div class="flex justify-between gap-3">
            <dt class="text-muted-foreground">Retrievals with ids (S4)</dt>
            <dd class="tabular-nums" data-testid="guard-s4">
              <strong>{{ formatRatio(content.guard.s4Coverage.ratio) }}</strong>
              · {{ content.guard.s4Coverage.numerator }} of
              {{ content.guard.s4Coverage.denominator }}
            </dd>
          </div>
        </dl>
      </div>
    </DataFigure>

    <div
      v-if="page && page.items.length === 0"
      class="rounded-lg border border-dashed border-border bg-muted/20 p-8 text-center"
      data-testid="never-empty"
    >
      <PartyPopper class="mx-auto mb-3 size-6 text-muted-foreground" />
      <p class="text-sm font-medium">Every live chunk was retrieved</p>
      <p class="mx-auto mt-1 max-w-md text-sm text-muted-foreground">
        In this range each chunk of the index was returned at least once. The
        figure above is a known zero: the retrieved ids match the index.
      </p>
    </div>

    <div v-else-if="page" class="rounded-lg border border-border bg-card">
      <Table v-if="page.level === 'documents'" data-testid="never-documents">
        <TableHeader>
          <TableRow>
            <TableHead>Document</TableHead>
            <TableHead>Index</TableHead>
            <TableHead class="text-right">Never retrieved</TableHead>
            <TableHead class="text-right">Live chunks</TableHead>
            <TableHead>In the index since</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow
            v-for="d in page.items"
            :key="`${d.indexName}/${d.sourceId}`"
            :class="d.sourceId === null ? 'bg-warning/5' : ''"
            data-testid="never-doc-row"
            :data-source-id="d.sourceId ?? 'unknown'"
          >
            <TableCell>
              <span v-if="d.sourceId" class="font-mono text-[13px]">{{
                d.sourceId
              }}</span>
              <span
                v-else
                class="flex items-center gap-2 text-sm"
                data-testid="never-unknown-source"
              >
                Unknown source
                <Badge variant="outline" class="border-warning/50 text-warning"
                  ><CircleHelp />no source_id</Badge
                >
              </span>
            </TableCell>
            <TableCell class="font-mono text-xs">{{ d.indexName }}</TableCell>
            <TableCell class="text-right tabular-nums"
              ><strong>{{ d.neverRetrievedChunks }}</strong></TableCell
            >
            <TableCell class="text-right tabular-nums text-muted-foreground">{{
              d.liveChunks
            }}</TableCell>
            <TableCell class="text-muted-foreground">{{
              formatDateTime(d.inIndexSince)
            }}</TableCell>
          </TableRow>
        </TableBody>
      </Table>
      <Table v-else data-testid="never-chunks">
        <TableHeader>
          <TableRow>
            <TableHead>Chunk id</TableHead>
            <TableHead>Index</TableHead>
            <TableHead>Source</TableHead>
            <TableHead>Version</TableHead>
            <TableHead>In the index since</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow
            v-for="c in page.items"
            :key="c.chunkId"
            data-testid="never-chunk-row"
          >
            <TableCell class="font-mono text-[13px]">{{ c.chunkId }}</TableCell>
            <TableCell class="font-mono text-xs">{{ c.indexName }}</TableCell>
            <TableCell>
              <span v-if="c.sourceId" class="font-mono text-[13px]">{{
                c.sourceId
              }}</span>
              <span v-else class="text-sm text-muted-foreground"
                >unknown source</span
              >
            </TableCell>
            <TableCell class="font-mono text-xs">{{
              c.version ?? "none declared"
            }}</TableCell>
            <TableCell class="text-muted-foreground">{{
              formatDateTime(c.inIndexSince)
            }}</TableCell>
          </TableRow>
        </TableBody>
      </Table>
      <p
        v-if="page.nextCursor"
        class="border-t border-border px-4 py-2 text-xs text-muted-foreground"
      >
        <span class="text-primary">Next page</span> (cursor)
      </p>
    </div>
  </div>
</template>
