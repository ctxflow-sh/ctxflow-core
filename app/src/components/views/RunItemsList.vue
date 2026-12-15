<script setup lang="ts">
/**
 * What a pipeline run generated: chips per kind (the counts are the whole run's) and a table of the items,
 * a keyset page at a time. A row picks the item, which lights its path on the graph. The list is narrowed
 * by kind, by a step or by a data edge of the graph; the server does it, so there is no text filter over a
 * partial page.
 */
import { Check, X } from "@lucide/vue";
import type { ArtifactCount, RunItem } from "#shared/pipelines";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import ViewError from "@/components/views/ViewError.vue";
import { isSamePick, type PickedItem } from "@/composables/useRunPageState";
import { versionText } from "@/lib/run-graph";

const props = defineProps<{
  kinds: ArtifactCount[];
  items: RunItem[];
  pending: boolean;
  error: boolean;
  hasMore: boolean;
  loadingMore: boolean;
  /** The rows are those of the previous filter while the new one loads: they are dimmed and cannot be paged. */
  stale?: boolean;
  /** The run is partial (it has more steps or writes than the read covers). */
  truncated: boolean;
  kind: string | null;
  /** Step the list is narrowed to, and the words for the edge it is narrowed to. */
  step: string | null;
  edgeText: string | null;
  picked: PickedItem | null;
  /** The steps declared no data at all. */
  noData: boolean;
}>();
defineEmits<{
  setKind: [kind: string | null];
  clearStep: [];
  clearEdge: [];
  pick: [item: RunItem];
  loadMore: [];
  retry: [];
}>();

const total = (): number => props.kinds.reduce((n, k) => n + k.count, 0);
const kindName = (k: string): string => (k === "" ? "value" : k);
const isPicked = (i: RunItem): boolean => isSamePick(props.picked, i);
const steps = (ids: string[]): string =>
  ids.length === 0 ? "—" : ids.join(", ");
const chip =
  "inline-flex h-8 items-center gap-2 rounded-md border px-3 text-[13px] outline-none transition-colors duration-(--fc-hover) focus-visible:ring-3 focus-visible:ring-ring/50";
</script>

<template>
  <div class="flex flex-col gap-3 pt-1" data-testid="run-items">
    <div class="flex flex-wrap items-center gap-2" data-testid="run-kinds">
      <button
        type="button"
        :class="[
          chip,
          kind === null
            ? 'border-primary bg-primary/15 text-foreground'
            : 'border-border text-muted-foreground hover:text-foreground',
        ]"
        :aria-pressed="kind === null"
        data-testid="kind-chip"
        data-kind=""
        @click="$emit('setKind', null)"
      >
        All
        <span class="tabular-nums text-muted-foreground">{{ total() }}</span>
      </button>
      <button
        v-for="k in kinds"
        :key="k.kind"
        type="button"
        :class="[
          chip,
          kind === k.kind
            ? 'border-primary bg-primary/15 text-foreground'
            : 'border-border text-muted-foreground hover:text-foreground',
        ]"
        :aria-pressed="kind === k.kind"
        data-testid="kind-chip"
        :data-kind="k.kind"
        @click="$emit('setKind', k.kind)"
      >
        {{ kindName(k.kind) }}
        <span class="tabular-nums text-muted-foreground">{{ k.count }}</span>
      </button>
      <template v-if="step !== null || edgeText !== null">
        <span class="mx-1 h-5 w-px bg-border" aria-hidden="true" />
        <button
          v-if="step !== null"
          type="button"
          :class="[chip, 'border-primary/60 text-foreground']"
          :aria-label="`Remove the filter: step ${step}`"
          data-testid="filter-step"
          @click="$emit('clearStep')"
        >
          step {{ step }} <X class="size-3.5" aria-hidden="true" />
        </button>
        <button
          v-if="edgeText !== null"
          type="button"
          :class="[chip, 'border-primary/60 text-foreground']"
          :aria-label="`Remove the filter: edge ${edgeText}`"
          data-testid="filter-edge"
          @click="$emit('clearEdge')"
        >
          edge {{ edgeText }} <X class="size-3.5" aria-hidden="true" />
        </button>
      </template>
    </div>
    <p
      v-if="truncated"
      class="text-xs text-warning"
      data-testid="run-items-partial"
    >
      Partial: the run has more steps or writes than this read covers, so the
      items and counts are incomplete.
    </p>

    <div
      v-if="pending"
      class="flex flex-col gap-2"
      data-testid="run-items-loading"
    >
      <Skeleton v-for="n in 4" :key="n" class="h-8 w-full" />
    </div>
    <ViewError v-else-if="error" what="the items" @retry="$emit('retry')" />
    <p
      v-else-if="items.length === 0"
      class="rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground"
      data-testid="run-items-empty"
    >
      <template v-if="noData">
        The steps of this run declared no inputs or outputs, so the graph shows
        only the order they ran in.
      </template>
      <template v-else>No items match.</template>
    </p>
    <template v-else>
      <table
        :class="[
          'w-full text-left text-[13px] transition-opacity',
          stale ? 'opacity-50' : '',
        ]"
        :aria-busy="stale"
        data-testid="run-items-table"
      >
        <thead>
          <tr class="text-xs text-muted-foreground">
            <th scope="col" class="px-2 py-1.5 font-medium">Item</th>
            <th scope="col" class="px-2 py-1.5 font-medium">Kind</th>
            <th scope="col" class="px-2 py-1.5 font-medium">Version</th>
            <th
              scope="col"
              class="hidden px-2 py-1.5 font-medium md:table-cell"
            >
              Produced by
            </th>
            <th
              scope="col"
              class="hidden px-2 py-1.5 font-medium md:table-cell"
            >
              Consumed by
            </th>
          </tr>
        </thead>
        <tbody class="divide-y divide-border border-y border-border">
          <tr
            v-for="i in items"
            :key="`${i.kind}:${i.ref}:${i.versionKey}`"
            :class="[
              'cursor-pointer transition-colors duration-(--fc-hover)',
              isPicked(i) ? 'bg-primary/10' : 'hover:bg-accent/40',
            ]"
            data-testid="item-row"
            :data-kind="i.kind"
            :data-ref="i.ref"
            :data-selected="isPicked(i) ? 'true' : undefined"
            @click="$emit('pick', i)"
          >
            <td class="max-w-[18rem] px-2 py-1.5">
              <button
                type="button"
                class="flex max-w-full items-center gap-1.5 rounded-sm text-left outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
                :aria-pressed="isPicked(i)"
                :aria-label="`Show the path of ${i.name}`"
                data-testid="item-pick"
                @click.stop="$emit('pick', i)"
              >
                <Check
                  v-if="isPicked(i)"
                  class="size-3.5 shrink-0 text-primary"
                  aria-hidden="true"
                />
                <span class="truncate">{{ i.name }}</span>
              </button>
            </td>
            <td class="px-2 py-1.5 text-muted-foreground">
              {{ kindName(i.kind) }}
            </td>
            <td
              class="px-2 py-1.5 font-mono text-xs text-muted-foreground"
              :title="versionText(i).full || undefined"
              data-testid="item-version"
            >
              {{ versionText(i).text }}
            </td>
            <td
              class="hidden max-w-[16rem] truncate px-2 py-1.5 text-muted-foreground md:table-cell"
            >
              {{ steps(i.producedBy) }}
            </td>
            <td
              class="hidden max-w-[16rem] truncate px-2 py-1.5 text-muted-foreground md:table-cell"
            >
              {{ steps(i.consumedBy) }}
            </td>
          </tr>
        </tbody>
      </table>
      <div class="flex items-center gap-3 text-xs text-muted-foreground">
        <span data-testid="run-items-count">{{ items.length }} shown</span>
        <Button
          v-if="hasMore"
          variant="outline"
          size="sm"
          :disabled="loadingMore || stale"
          data-testid="run-items-more"
          @click="$emit('loadMore')"
        >
          {{ loadingMore || stale ? "Loading…" : "Load more" }}
        </Button>
      </div>
    </template>
  </div>
</template>
