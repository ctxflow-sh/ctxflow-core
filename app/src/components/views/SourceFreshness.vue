<script setup lang="ts">
/** Sources view: renders one `SourceFreshness` response (each source against the index): a strip of totals and the table. */

import { RouterLink } from "vue-router";
import { computed } from "vue";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { FolderSync } from "@lucide/vue";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import StatusChip from "@/components/views/StatusChip.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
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
  shortHash,
  versionLabel,
} from "@/lib/format";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import type { Figure } from "@/lib/figure";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import type {
  AnalyticsSourceFreshnessBody as SourceFreshness,
  AnalyticsSourceRowBody as SourceRow,
  AnalyticsSourcesTotalsBody as SourcesTotals,
} from "@/generated/api/types.gen";

const pathOf = useEnvPathOf();

/** The words of each observer level. */
const LEVEL_LABEL: Record<SourceRow["level"], string> = {
  "versions-only": "versions only",
  "content-hashes": "content hashes",
};
const props = defineProps<{
  data: SourceFreshness;
  /** Page above the current one exists (the cursor trail is the page's). */
  hasNewer?: boolean;
  /** A page is on its way (the pagination shows it). */
  busy?: boolean;
}>();
defineEmits<{ newer: []; older: [] }>();

/** The raw version and the hash the label stands for, for the tooltip. */
function versionTitle(r: SourceRow): string | undefined {
  const parts = [r.version, r.hash === null ? null : shortHash(r.hash)].filter(
    (p): p is string => p !== null,
  );
  return parts.length === 0 ? undefined : parts.join(" · ");
}

const TOTALS: { key: keyof SourcesTotals; label: string; hint: string }[] = [
  { key: "observed", label: "Observed", hint: "Sources seen at any time." },
  {
    key: "changedInRange",
    label: "Changed",
    hint: "Sources changed in the range. Resyncs do not count.",
  },
  {
    key: "deletedStillIndexed",
    label: "Deleted, indexed",
    hint: "Deleted in the source, chunks still in the index. Needs cleanup.",
  },
  {
    key: "indexBehind",
    label: "Sources not reindexed",
    hint: "Sources that changed and whose index still holds the old version. Counts sources, not chunks.",
  },
];

const hasRows = computed(() => props.data.items.length > 0);
const sourceMissing = computed(
  () => props.data.totals.observed.status === "unavailable",
);
/** Why the columns of the list are n/a: the distinct reasons the API gave, in order of appearance. */
const naNotes = computed(() => {
  const reasons = new Set<string>();
  for (const r of props.data.items) {
    for (const f of [r.liveChunks, r.indexUpToDate, r.deletedStillIndexed]) {
      if (f.status === "unavailable") reasons.add(f.reason);
    }
  }
  return [...reasons];
});

function fig(k: keyof SourcesTotals): Figure<number> {
  return props.data.totals[k];
}
</script>

<template>
  <div class="flex min-h-0 flex-1 flex-col" data-testid="sources-view">
    <KpiStrip :cols="4">
      <KpiTile
        v-for="t in TOTALS"
        :key="t.key"
        :title="t.label"
        :value="fig(t.key).value ?? undefined"
        :tone="
          (t.key === 'deletedStillIndexed' || t.key === 'indexBehind') &&
          (fig(t.key).value ?? 0) > 0
            ? 'attention'
            : 'neutral'
        "
        :sub="fig(t.key).status === 'partial' ? 'partial' : undefined"
        :info="t.hint"
        :docs-path="fig(t.key).docsPath"
        :unavailable="
          fig(t.key).status === 'unavailable'
            ? { reason: fig(t.key).reason }
            : undefined
        "
        :testid="`total-${t.key}`"
        value-testid="total-value"
      >
        <template v-if="fig(t.key).unlockedBy" #info>
          <p data-testid="figure-unlocked-by">
            <span class="text-muted-foreground">Unlocked by </span
            ><DocLinkedText :text="fig(t.key).unlockedBy ?? ''" />
          </p>
        </template>
      </KpiTile>
    </KpiStrip>

    <Panel scroll>
      <template #header>
        <PanelHeader title="Sources" :count="data.items.length">
          <InfoPopover
            label="the order"
            text="Order: deleted with live chunks, then index behind, then last change, newest first."
          />
        </PanelHeader>
      </template>
      <PanelEmpty
        v-if="!hasRows && !sourceMissing"
        variant="centered"
        data-testid="sources-empty"
      >
        <FolderSync class="mx-auto mb-3 size-6 text-muted-foreground" />
        <p class="text-sm font-medium">No sources</p>
      </PanelEmpty>

      <div
        v-else-if="sourceMissing"
        class="m-3 flex items-center gap-2 rounded-lg border border-dashed border-border bg-muted/20 px-4 py-3 text-sm"
        data-testid="sources-na"
      >
        <StatusChip kind="na" />
        <span>Source list</span>
        <InfoPopover
          label="the source list"
          :text="data.totals.observed.reason"
          :unlocked-by="data.totals.observed.unlockedBy"
          :docs-path="data.totals.observed.docsPath"
        />
      </div>

      <div v-else>
        <Table size="dense" :class="CARD_TABLE" data-testid="sources-table">
          <TableHeader :class="CARD_HEAD">
            <TableRow>
              <TableHead>Source</TableHead>
              <TableHead>Version</TableHead>
              <TableHead>Op</TableHead>
              <TableHead>Changed</TableHead>
              <TableHead class="text-right">Chunks</TableHead>
              <TableHead>
                <span class="inline-flex items-center gap-1"
                  >Index<InfoPopover
                    label="Index"
                    text="Level reported by the retired observers (older data only): versions only, or versions and content hashes."
                    testid="sources-levels-info"
                    ><ul
                      class="flex flex-col gap-1"
                      data-testid="sources-levels"
                    >
                      <li
                        v-for="r in data.items"
                        :key="`${r.sourceName}/${r.sourceId}`"
                        class="flex items-center justify-between gap-3"
                        data-testid="sources-level-row"
                      >
                        <span class="truncate font-mono text-xs">{{
                          r.sourceId
                        }}</span><span class="font-mono text-xs">{{
                          LEVEL_LABEL[r.level]
                        }}</span>
                      </li>
                    </ul></InfoPopover
                  ></span
                >
              </TableHead>
              <TableHead />
            </TableRow>
          </TableHeader>
          <TableBody :class="CARD_BODY">
            <TableRow
              v-for="r in data.items"
              :key="`${r.sourceName}/${r.sourceId}`"
              :class="[
                CARD_ROW,
                'max-md:grid-cols-1',
                r.deletedStillIndexed.value ? 'bg-destructive/5' : '',
              ]"
              data-testid="source-row"
              :data-source-id="r.sourceId"
              :data-level="r.level"
            >
              <TableCell :class="[CARD_CELL, 'whitespace-nowrap']">
                <span class="max-md:block max-md:truncate">
                  <span
                    :class="
                      documentNameClass(documentName(r.sourceTitle, r.sourceId))
                    "
                    :title="r.sourceId"
                    >{{ documentName(r.sourceTitle, r.sourceId).label }}</span
                  >
                  <span class="ml-2 text-xs text-muted-foreground">{{
                    r.sourceName
                  }}</span>
                  <RouterLink
                    :to="{
                      path: pathOf('conversations'),
                      query: { document: r.sourceId },
                    }"
                    class="ml-2 text-xs text-primary hover:underline"
                    data-testid="source-conversations-link"
                    >Conversations</RouterLink
                  >
                </span>
              </TableCell>
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                data-label="Version"
              >
                <span
                  class="text-xs max-md:text-sm"
                  :title="versionTitle(r)"
                  data-testid="cell-version"
                  >{{ versionLabel(r.version, r.versionFacts, true) }}</span
                >
              </TableCell>
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                class="font-mono text-xs"
                data-label="Op"
                >{{ r.op }}</TableCell
              >
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                class="whitespace-nowrap"
                data-label="Changed"
                data-testid="cell-changed"
              >
                <template v-if="r.lastChangedAt">{{
                  formatDateTime(r.lastChangedAt)
                }}</template>
                <span v-else class="text-xs text-muted-foreground"
                  >seen {{ formatDateTime(r.firstObservedAt) }}</span
                >
              </TableCell>
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                class="text-right tabular-nums"
                data-label="Chunks"
                data-testid="cell-chunks"
              >
                <template v-if="r.liveChunks.value !== null">{{
                  r.liveChunks.value
                }}</template>
                <StatusChip v-else kind="na" icon-only word-below-md />
              </TableCell>
              <TableCell
                :class="[CARD_CELL, CARD_LABELLED]"
                data-label="Index"
                data-testid="cell-current"
              >
                <StatusChip
                  v-if="r.indexUpToDate.value !== null"
                  :kind="r.indexUpToDate.value ? 'ok' : 'warning'"
                  icon-only
                  word-below-md
                  :label="r.indexUpToDate.value ? 'current' : 'behind'"
                />
                <StatusChip
                  v-else
                  kind="na"
                  icon-only
                  word-below-md
                  :label="
                    r.level === 'versions-only' ? 'needs content hashes' : 'n/a'
                  "
                  :data-testid="
                    r.level === 'versions-only'
                      ? 'cell-needs-content-hashes'
                      : undefined
                  "
                />
              </TableCell>
              <TableCell :class="[CARD_CELL, 'max-md:empty:hidden']">
                <StatusChip
                  v-if="r.deletedStillIndexed.value"
                  kind="deleted"
                  icon-only
                  word-below-md
                  label="deleted in source, still in index"
                  data-testid="flag-deleted-indexed"
                />
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>

      <div
        v-if="naNotes.length > 0"
        class="flex items-center gap-1.5 px-3 py-2 text-xs text-muted-foreground"
        data-testid="sources-na-columns"
      >
        <StatusChip kind="na" /> columns
        <InfoPopover label="the n/a columns" testid="sources-n1-note">
          <p v-for="n in naNotes" :key="n">{{ n }}</p>
        </InfoPopover>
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
      order="attention first"
      @newer="$emit('newer')"
      @older="$emit('older')"
    />
  </div>
</template>
