<script setup lang="ts">
/**
 * The detail of one document of the consulted catalog, the body of its panel: how often it was
 * retrieved (with the link to the conversations that retrieved it), its versions and its chunks, a page
 * at a time. The chunks are read by the page; this only shows them.
 */

import { RouterLink } from "vue-router";
import type { RouteLocationRaw } from "vue-router";
import { Button } from "@/components/ui/button";
import PanelHeader from "@/components/views/PanelHeader.vue";
import { documentConversationsTo, type CatalogDoc } from "@/lib/catalog-doc";
import { formatDateTime, plural, versionLabel } from "@/lib/format";
import type { AnalyticsCatalogChunk as CatalogChunk } from "@/generated/api/types.gen";

const props = defineProps<{
  doc: CatalogDoc;
  /** Chunks of the document once loaded; null while the first page loads. */
  chunks: { items: CatalogChunk[]; hasMore: boolean } | null;
  /** A page of chunks is loading: "More chunks" is disabled meanwhile. */
  loadingMore?: boolean;
  /** Message of the page of chunks that failed. */
  error?: string | null;
  /** Conversations list of the environment: the count opens it as `?document=`. */
  conversationsPath: string;
  /** The range params of the URL: the list opens on the same range. */
  range: Record<string, string>;
}>();
defineEmits<{ moreChunks: []; retry: [] }>();

/** Conversations that retrieved the document; null for the unattributed bucket (it names no document). */
const conversations = (): RouteLocationRaw | null =>
  props.doc.sourceId === null
    ? null
    : documentConversationsTo(
        props.conversationsPath,
        props.doc.sourceId,
        props.range,
      );
</script>

<template>
  <div data-testid="catalog-panel">
    <dl
      class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1.5 px-3.5 py-3 text-[13px]"
    >
      <dt class="text-muted-foreground">Chunks</dt>
      <dd class="tabular-nums">{{ doc.chunks }}</dd>
      <dt class="text-muted-foreground">Chunks delivered</dt>
      <dd class="tabular-nums" data-testid="catalog-panel-retrieved">
        {{ doc.retrieved }} in {{ plural(doc.turns, "turn") }}
        <RouterLink
          v-if="conversations()"
          :to="conversations() ?? ''"
          class="ml-2 text-xs text-primary underline-offset-2 hover:underline"
          data-testid="catalog-panel-conversations"
          >View conversations</RouterLink
        >
      </dd>
      <dt class="text-muted-foreground">Last retrieved</dt>
      <dd>{{ formatDateTime(doc.lastRetrievedAt) }}</dd>
      <dt class="text-muted-foreground">Versions</dt>
      <dd data-testid="catalog-panel-versions">
        <span
          v-if="doc.versionsCount === 0"
          class="text-xs text-muted-foreground"
          >none declared</span
        >
        <ul v-else class="flex flex-col gap-0.5">
          <li v-for="(v, i) in doc.versions" :key="v" class="text-xs">
            {{
              versionLabel(
                v,
                doc.versionFacts[i] ?? null,
                doc.versionsLookedUp,
              )
            }}<span v-if="i === 0" class="text-muted-foreground">
              · latest</span
            >
          </li>
          <li
            v-if="doc.versionsCount > doc.versions.length"
            class="text-xs text-muted-foreground"
          >
            +{{ doc.versionsCount - doc.versions.length }} earlier
          </li>
        </ul>
      </dd>
    </dl>

    <section data-testid="catalog-chunks">
      <PanelHeader title="Chunks" :count="chunks?.items.length" />
      <template v-if="chunks">
        <p
          v-if="chunks.items.length === 0"
          class="px-3.5 py-3 text-sm text-muted-foreground"
        >
          No chunks in the range.
        </p>
        <ul v-else class="divide-y divide-border">
          <li
            v-for="c in chunks.items"
            :key="c.itemRef"
            class="grid grid-cols-[minmax(0,1fr)_auto_auto] items-baseline gap-x-4 px-3.5 py-1.5 text-[13px]"
            data-testid="catalog-chunk-row"
          >
            <code class="truncate font-mono text-xs">{{ c.itemRef }}</code>
            <span class="tabular-nums">{{ c.retrieved }} retrieved</span>
            <span class="font-mono text-xs text-muted-foreground">{{
              c.versions[0]
            }}</span>
          </li>
        </ul>
        <button
          v-if="chunks.hasMore"
          type="button"
          class="m-3.5 text-sm text-primary hover:underline disabled:opacity-50"
          :disabled="loadingMore"
          data-testid="catalog-chunks-more"
          @click="$emit('moreChunks')"
        >
          More chunks
        </button>
      </template>
      <p
        v-else-if="!error"
        class="px-3.5 py-3 text-sm text-muted-foreground"
        data-testid="catalog-chunks-loading"
      >
        Loading chunks...
      </p>
      <div
        v-if="error"
        class="flex items-center gap-3 px-3.5 py-3 text-sm"
        data-testid="catalog-chunks-error"
      >
        <span class="text-destructive">{{ error }}</span>
        <Button
          variant="outline"
          size="sm"
          data-testid="catalog-chunks-retry"
          @click="$emit('retry')"
        >
          Try again
        </Button>
      </div>
    </section>
  </div>
</template>
