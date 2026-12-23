<script setup lang="ts">
import { useQuery } from "@tanstack/vue-query";
/**
 * What the agent consulted: the project catalog filtered by this environment. A row opens its
 * document (`doc` in the query) in a panel with its chunks and versions.
 */

import PanelEmpty from "@/components/views/PanelEmpty.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import { ref, computed, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useKeysetPager } from "@/composables/useKeysetPager";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { useViewLoading } from "@/composables/useViewLoading";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useTitle } from "@vueuse/core";
import CatalogDocumentPanel from "@/components/views/CatalogDocumentPanel.vue";
import CatalogTable from "@/components/views/CatalogTable.vue";
import CatalogTabs from "@/components/views/CatalogTabs.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import NeverRetrievedPanel from "@/components/views/NeverRetrievedPanel.vue";
import SplitView from "@/components/views/SplitView.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import Panel from "@/components/views/Panel.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { docKey, type CatalogDoc } from "@/lib/catalog-doc";
import { catalogTabOf } from "@/lib/catalog-tabs";
import { documentName, documentNameClass } from "@/lib/format";
import { errorMessage } from "@/lib/errors";
import { listCatalogDocumentsOptions } from "@/generated/api/@tanstack/vue-query.gen";
import { listCatalogChunks } from "@/generated/api/sdk.gen";
import type { AnalyticsCatalogChunk as CatalogChunk } from "@/generated/api/types.gen";

const env = useEnvironmentView();
const route = useRoute();
const router = useRouter();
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
} = useWindowRead(reads, {
  query: () =>
    listCatalogDocumentsOptions({
      path: { projectId: env.projectId },
      query: { cursor: pager.cursor.value, ...slice.value },
    }),
  // The documents load only while their tab is open (the other tab has its own read).
  enabled: () => tab.value === "consulted",
});
reads.restorePoint(pager.snapshot, pager.restore);
const loading = useViewLoading(reads);

const available = computed(() => env.missing(["retrieval-ids"]).length === 0);

/** The range params of the URL; without them the other views keep the same remembered range. */
const urlRange = computed<Record<string, string>>(() =>
  Object.fromEntries(
    ["range", "from", "to"].flatMap((key) => {
      const v = route.query[key];
      return typeof v === "string" ? [[key, v]] : [];
    }),
  ),
);
/** `doc` of the query. */
const wanted = computed(() => {
  const key = route.query.doc;
  return typeof key === "string" ? key : "";
});
const listed = computed(
  () => page.value?.items.find((d) => docKey(d) === wanted.value) ?? null,
);
/** A linked document that the page on screen does not list is read by itself. */
const sought = useQuery(
  computed(() => ({
    ...listCatalogDocumentsOptions({
      path: { projectId: env.projectId },
      query: { source: wanted.value, ...slice.value },
    }),
    enabled:
      wanted.value !== "" &&
      page.value !== null &&
      page.value !== undefined &&
      listed.value === null,
  })),
);
/** The document of the panel: the one `doc` names, when the range holds it. */
const selected = computed(
  () =>
    listed.value ??
    sought.data.value?.items.find((d) => docKey(d) === wanted.value) ??
    null,
);
/** Chunks of the open document, accumulated over their pages. */
const open = ref<CatalogDoc | null>(null);
const chunks = ref<{
  sourceId: string | null;
  items: CatalogChunk[];
  hasMore: boolean;
} | null>(null);
const chunksCursor = ref<string | null>(null);
const chunksError = ref<string | null>(null);
/** A page of chunks is being loaded: further "more" clicks wait for it. */
const loadingChunks = ref(false);
/** Number of the latest request of chunks: an answer to an older one is dropped. */
let chunksRequest = 0;

/** Loads one page of chunks of the open document and appends it. */
async function loadChunks(
  doc: CatalogDoc,
  cursor: string | null,
): Promise<void> {
  if (loadingChunks.value) return;
  loadingChunks.value = true;
  chunksError.value = null;
  const request = ++chunksRequest;
  try {
    const res = (
      await listCatalogChunks({
        path: { projectId: env.projectId },
        query: {
          cursor: cursor ?? undefined,
          ...slice.value,
          ...(doc.sourceId === null
            ? { unknownSource: true }
            : { source: doc.sourceId }),
        },
        throwOnError: true,
      })
    ).data;
    if (request !== chunksRequest) return;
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
    if (request === chunksRequest) {
      chunksError.value = errorMessage(e, "Could not load the chunks.");
    }
  } finally {
    if (request === chunksRequest) loadingChunks.value = false;
  }
}

function expand(doc: CatalogDoc | null): void {
  chunksRequest++;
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
/** Chooses the document of the panel (null closes it); the choice is in the URL. */
function select(doc: CatalogDoc | null): void {
  const query = { ...route.query };
  if (doc === null) delete query.doc;
  else query.doc = docKey(doc);
  void router.replace({ query });
}
// The chunks follow the document of the panel and are read again with every new page of documents.
watch(
  [() => (selected.value === null ? null : docKey(selected.value)), page],
  () => expand(selected.value),
  { immediate: true },
);
// A `doc` that the range does not hold is no selection: it leaves the URL.
watch([page, sought.data], ([p, found]) => {
  if (p && found && wanted.value !== "" && selected.value === null) {
    select(null);
  }
});
/** Another page of documents closes the panel: its document belongs to the page that is left. */
function older(): void {
  const next = page.value?.nextCursor;
  if (!next) return;
  select(null);
  pager.older(next);
}
function newer(): void {
  select(null);
  pager.newer();
}
/** A new range starts from the newest page. */
watch(env.rangeKey, () => {
  if (!env.restoring.value) pager.reset();
});
env.refreshWhenReady(refresh);
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage workspace>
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
            :missing="env.missing(['retrieval-ids'])"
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
            <ViewError
              v-if="listed === null && sought.isError.value"
              class="m-3"
              what="the document"
              @retry="void sought.refetch()"
            />
            <SplitView
              :open="selected !== null"
              storage-key="catalog-document"
              label="Documents"
              @close="select(null)"
            >
              <template #list>
                <div class="flex h-full min-h-0 flex-col">
                  <Panel scroll>
                    <PanelEmpty
                      v-if="page.items.length === 0"
                      data-testid="catalog-empty"
                    >
                      No retrievals in this environment for the range.
                    </PanelEmpty>
                    <template v-else>
                      <UnavailableBanner
                        v-if="env.missing(['item-metadata']).length > 0"
                        class="m-3"
                        what="Document names and versions"
                        :missing="env.missing(['item-metadata'])"
                        testid="unavailable-catalog-metadata"
                      />
                      <CatalogTable
                        :key="`${env.rangeKey.value}|${pager.cursor.value ?? 'first'}`"
                        :page="page"
                        :selected="selected === null ? null : docKey(selected)"
                        :conversations-path="env.pathOf('conversations')"
                        :range="urlRange"
                        @select="select"
                      />
                    </template>
                  </Panel>
                  <PaginationBar
                    v-if="page.items.length > 0"
                    docked
                    :shown="page.items.length"
                    noun="documents"
                    order="most retrieved first, unattributed last"
                    :has-newer="pager.hasNewer.value"
                    :has-older="page.nextCursor !== null"
                    :busy="loading.busy.value"
                    @newer="newer"
                    @older="older"
                  />
                </div>
              </template>
              <template #detail-header>
                <span
                  v-if="selected"
                  class="min-w-0 truncate text-sm font-medium"
                  :class="
                    selected.sourceId
                      ? documentNameClass(
                          documentName(selected.sourceTitle, selected.sourceId),
                        )
                      : ''
                  "
                  data-testid="catalog-panel-title"
                  >{{
                    selected.sourceId
                      ? documentName(selected.sourceTitle, selected.sourceId)
                          .label
                      : "Unattributed"
                  }}</span
                >
              </template>
              <template #detail>
                <CatalogDocumentPanel
                  v-if="selected"
                  :doc="selected"
                  :chunks="chunks"
                  :loading-more="loadingChunks"
                  :error="chunksError"
                  :conversations-path="env.pathOf('conversations')"
                  :range="urlRange"
                  @more-chunks="moreChunks"
                  @retry="retryChunks"
                />
              </template>
            </SplitView>
          </BusyRegion>
        </template>
      </EnvironmentGate>
    </EdgePage>
  </EnvironmentBoundary>
</template>
