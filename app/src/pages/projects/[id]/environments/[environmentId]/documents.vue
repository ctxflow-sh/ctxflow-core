<script setup lang="ts">
/** What the agent consulted: the project catalog filtered by this environment. */

import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { ref, computed, watch } from "vue";
import { useRoute } from "vue-router";
import { useKeysetPager } from "@/composables/useKeysetPager";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { useViewLoading } from "@/composables/useViewLoading";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useTitle } from "@vueuse/core";
import type { CatalogChunk, DocumentsPage } from "#shared/catalog";
import CatalogTable from "@/components/views/CatalogTable.vue";
import CatalogTabs from "@/components/views/CatalogTabs.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import NeverRetrievedPanel from "@/components/views/NeverRetrievedPanel.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import Panel from "@/components/views/Panel.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import RangePicker from "@/components/app/RangePicker.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { catalogTabOf } from "@/lib/catalog-tabs";
import { errorMessage } from "@/lib/errors";
import { orpc } from "@/lib/orpc";

const env = useEnvironmentView();
const route = useRoute();
const tab = computed(() => catalogTabOf(route.query.tab));
useTitle(() => `Documents · ${env.environmentName.value} · ctxflow`);

const slice = computed(() => ({
  ...env.range.value,
  environment: env.environmentId,
}));

const pager = useKeysetPager();
const reads = useViewReads("Documents", env);
const {
  data: page,
  error,
  refresh,
} = useWindowRead<DocumentsPage>(reads, {
  query: () =>
    orpc.projects.catalog.documents.queryOptions({
      input: {
        projectId: env.projectId,
        ...slice.value,
        cursor: pager.cursor.value,
      },
    }),
  // The documents load only while their tab is open (the other tab has its own read).
  enabled: () => tab.value === "consulted",
});
reads.restorePoint(pager.snapshot, pager.restore);
const loading = useViewLoading(reads);

const available = computed(() => env.missing(["S4"]).length === 0);

/** Chunks of the open document, accumulated over their pages. */
const open = ref<DocumentsPage["items"][number] | null>(null);
const chunks = ref<{
  sourceId: string | null;
  items: CatalogChunk[];
  hasMore: boolean;
} | null>(null);
const chunksCursor = ref<string | null>(null);
const chunksError = ref<string | null>(null);
/** A page of chunks is being loaded: further "more" clicks wait for it. */
const loadingChunks = ref(false);

/** Loads one page of chunks of the open document and appends it. */
async function loadChunks(
  doc: NonNullable<typeof open.value>,
  cursor: string | null,
): Promise<void> {
  if (loadingChunks.value) return;
  loadingChunks.value = true;
  chunksError.value = null;
  try {
    const res = await orpc.projects.catalog.chunks.call({
      projectId: env.projectId,
      ...slice.value,
      ...(doc.sourceId === null
        ? { unknownSource: true }
        : { source: doc.sourceId }),
      cursor: cursor ?? undefined,
    });
    if (open.value?.sourceId !== doc.sourceId) return;
    chunks.value = {
      sourceId: doc.sourceId,
      items: [
        ...(cursor === null ? [] : (chunks.value?.items ?? [])),
        ...res.items,
      ],
      hasMore: res.nextCursor !== null,
    };
    chunksCursor.value = res.nextCursor;
  } catch (e) {
    chunksError.value = errorMessage(e, "Could not load the chunks.");
  } finally {
    if (open.value?.sourceId === doc.sourceId) loadingChunks.value = false;
  }
}

function expand(doc: NonNullable<typeof open.value> | null): void {
  loadingChunks.value = false;
  open.value = doc;
  chunks.value = null;
  chunksCursor.value = null;
  if (doc !== null) void loadChunks(doc, null);
}
/** Asks again for the page of chunks that failed. */
function retryChunks(): void {
  if (open.value !== null) void loadChunks(open.value, chunksCursor.value);
}
function moreChunks(): void {
  if (open.value !== null && chunksCursor.value !== null) {
    void loadChunks(open.value, chunksCursor.value);
  }
}
/** Closes the open row when the page of documents changes. */
function older(): void {
  const next = page.value?.nextCursor;
  if (next) changePage(() => pager.older(next));
}
/** A new range starts from the newest page with nothing expanded. */
watch(env.rangeKey, () => {
  if (env.restoring.value) return;
  expand(null);
  pager.reset();
});
env.refreshWhenReady(async () => {
  expand(null);
  await refresh();
});
function changePage(move: () => void): void {
  expand(null);
  move();
}
</script>

<template>
  <EnvironmentBoundary :env="env">
    <div class="flex min-h-0 flex-1 flex-col lg:overflow-hidden" data-page-edge>
      <RangePicker
        :preset="env.rangePreset.value"
        :range="env.range.value"
        v-bind="loading.picker.value"
        @select="env.setRange"
        @apply="env.setCustomRange"
      />
      <ViewHeader
        title="Documents"
        info="Which documents and chunks the agent was handed, and how often."
      />
      <EnvironmentGate
        :state="env.state.value"
        :loading="loading"
        :caps="env.caps.value"
        :keys-href="env.keysHref"
        :keys="env.keys.value"
        @check="env.recheck"
      >
        <NeverRetrievedPanel
          v-if="tab === 'never-retrieved'"
          :reads="reads"
          v-bind="loading.region.value"
          :environment-id="env.environmentId"
          :range="env.range.value"
          :range-key="env.rangeKey.value"
          :restoring="env.restoring.value"
        >
          <template #tabs
            ><CatalogTabs :current="tab" :query="route.query"
          /></template>
        </NeverRetrievedPanel>
        <template v-else>
          <Toolbar>
            <template #leading
              ><CatalogTabs :current="tab" :query="route.query"
            /></template>
          </Toolbar>
          <UnavailableBanner
            v-if="!available"
            class="m-3"
            what="Documents"
            :missing="env.missing(['S4'])"
            testid="unavailable-catalog"
          />
          <ViewError
            v-else-if="error"
            class="m-3"
            what="the documents"
            @retry="refresh()"
          />
          <ListSkeleton
            v-else-if="loading.skeleton.value && !page"
            class="p-3"
          />
          <BusyRegion
            v-else-if="page"
            class="flex min-h-0 flex-1 flex-col"
            v-bind="loading.region.value"
          >
            <Panel scroll>
              <p
                v-if="page.items.length === 0"
                class="m-3 rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
                data-testid="catalog-empty"
              >
                No retrievals in this environment for the range.
              </p>
              <template v-else>
                <UnavailableBanner
                  v-if="env.missing(['S5']).length > 0"
                  class="m-3"
                  what="Document names and versions"
                  :missing="env.missing(['S5'])"
                  testid="unavailable-catalog-metadata"
                />
                <CatalogTable
                  :key="`${env.rangeKey.value}|${pager.cursor.value ?? 'first'}`"
                  :page="page"
                  :chunks="chunks"
                  :loading-more="loadingChunks"
                  :conversations-path="env.pathOf('conversations')"
                  @expand="expand"
                  @more-chunks="moreChunks"
                />
                <div
                  v-if="chunksError"
                  class="flex items-center gap-3 px-3 pb-2 text-sm"
                  data-testid="catalog-chunks-error"
                >
                  <span class="text-destructive">{{ chunksError }}</span>
                  <Button
                    variant="outline"
                    size="sm"
                    data-testid="catalog-chunks-retry"
                    @click="retryChunks"
                  >
                    Try again
                  </Button>
                </div>
              </template>
            </Panel>
            <PaginationBar
              v-if="page.items.length > 0"
              class="shrink-0 border-t border-border bg-sidebar px-3 pt-2! pb-2"
              :shown="page.items.length"
              noun="documents"
              order="most retrieved first, unattributed last"
              :has-newer="pager.hasNewer.value"
              :has-older="page.nextCursor !== null"
              :busy="loading.busy.value"
              @newer="changePage(pager.newer)"
              @older="older"
            />
          </BusyRegion>
        </template>
      </EnvironmentGate>
    </div>
  </EnvironmentBoundary>
</template>
