<script setup lang="ts">
/** What the agent consulted: the project catalog filtered by this environment. */
import type { CatalogChunk, CatalogPage, DocumentsPage } from "#shared/catalog";
import CatalogTable from "@/components/views/CatalogTable.vue";
import CatalogTabs from "@/components/views/CatalogTabs.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import NeverRetrievedPanel from "@/components/views/NeverRetrievedPanel.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import ViewError from "@/components/views/ViewError.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { catalogTabOf } from "@/lib/catalog-tabs";
import { errorMessage } from "@/lib/errors";

const env = await useEnvironmentView();
const route = useRoute();
const tab = computed(() => catalogTabOf(route.query.tab));
useHead({ title: () => `Documents · ${env.environmentName} · ctxflow` });

const pid = encodeURIComponent(env.projectId);
const slice = computed(() => ({
  ...env.range.value,
  environment: env.environmentId,
}));

const pager = useKeysetPager();
const {
  data: page,
  error,
  refresh,
} = await useFetch<DocumentsPage>(`/api/projects/${pid}/catalog/documents`, {
  query: computed(() => ({ ...slice.value, cursor: pager.cursor.value })),
  // The documents load only while their tab is open (the other tab has its own request).
  immediate: tab.value === "consulted",
  watch: false,
});
watch([tab, () => JSON.stringify([slice.value, pager.cursor.value])], () => {
  if (tab.value === "consulted") void refresh();
});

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
    const res = await $fetch<CatalogPage<CatalogChunk>>(
      `/api/projects/${pid}/catalog/chunks`,
      {
        query: {
          ...slice.value,
          ...(doc.sourceId === null
            ? { unknownSource: true }
            : { source: doc.sourceId }),
          cursor: cursor ?? undefined,
        },
      },
    );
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
  <div class="mx-auto max-w-6xl">
    <RangePicker
      :preset="env.rangePreset.value"
      :range="env.range.value"
      @select="env.setRange"
      @apply="env.setCustomRange"
    />
    <ViewHeader
      title="Documents"
      info="Which documents and chunks the agent was handed, and how often."
    />
    <EnvironmentGate
      :state="env.state.value"
      :caps="env.caps.value"
      :keys-href="env.keysHref"
      :keys="env.keys.value"
      @check="env.recheck"
    >
      <NeverRetrievedPanel
        v-if="tab === 'never-retrieved'"
        :environment-id="env.environmentId"
        :range="env.range.value"
        :range-key="env.rangeKey.value"
      >
        <template #tabs
          ><CatalogTabs :current="tab" :query="route.query"
        /></template>
      </NeverRetrievedPanel>
      <template v-else>
        <CatalogTabs class="mb-4" :current="tab" :query="route.query" />
        <UnavailableBanner
          v-if="!available"
          what="Documents"
          :missing="env.missing(['S4'])"
          testid="unavailable-catalog"
        />
        <ViewError v-else-if="error" what="the documents" @retry="refresh()" />
        <template v-else-if="page">
          <p
            v-if="page.items.length === 0"
            class="rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
            data-testid="catalog-empty"
          >
            No retrievals in this environment for the range.
          </p>
          <template v-else>
            <UnavailableBanner
              v-if="env.missing(['S5']).length > 0"
              class="mb-4"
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
            <p
              v-if="chunksError"
              class="pt-2 text-sm text-destructive"
              data-testid="catalog-chunks-error"
            >
              {{ chunksError }}
            </p>
            <PaginationBar
              :shown="page.items.length"
              noun="documents"
              order="most retrieved first, unattributed last"
              :has-newer="pager.hasNewer.value"
              :has-older="page.nextCursor !== null"
              @newer="changePage(pager.newer)"
              @older="older"
            />
          </template>
        </template>
      </template>
    </EnvironmentGate>
  </div>
</template>
