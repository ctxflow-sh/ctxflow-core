<script setup lang="ts">
/** The runs of one open group of the grouped list: the first page, and the next ones on request. */
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { ref, computed, watch } from "vue";
import type { RouteLocationRaw } from "vue-router";
import type {
  ListPipelineRunsData,
  AnalyticsPipelineRunPage as PipelineRunPage,
  AnalyticsPipelineRunSummary as PipelineRunSummary,
} from "@/generated/api/types.gen";
import PipelineRunList from "@/components/views/PipelineRunList.vue";
import ListSkeleton from "@/components/views/skeletons/ListSkeleton.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Loader2Icon } from "@lucide/vue";
import { Button } from "@/components/ui/button";
import { useAfterDelay } from "@/composables/useAfterDelay";
import { listPipelineRunsOptions } from "@/generated/api/@tanstack/vue-query.gen";

type PipelinesQuery = ListPipelineRunsData["query"];

const props = defineProps<{
  environmentId: string;
  /** Filters, range, `groupBy` and `group` of the API for this group's runs. */
  query: Omit<PipelinesQuery, "limit" | "cursor">;
  rowTo: (row: PipelineRunSummary) => RouteLocationRaw;
}>();

const PAGE_SIZE = 20;
const queryClient = useQueryClient();
const {
  data: first,
  error,
  refetch: refresh,
  status,
} = useQuery(
  computed(() =>
    listPipelineRunsOptions({
      path: { environmentId: props.environmentId },
      query: { limit: PAGE_SIZE, ...props.query },
    }),
  ),
);
/** The runs of a page, when the answer is a page of runs (not of groups). */
const runsOf = (page: typeof first.value): PipelineRunPage | null =>
  page !== undefined && "items" in page ? page : null;
/** Runs of the later pages, and the cursor that leads to the next one. */
const more = ref<PipelineRunSummary[]>([]);
const cursor = ref<string | null>(null);
watch(
  first,
  (page) => {
    more.value = [];
    cursor.value = runsOf(page)?.nextCursor ?? null;
  },
  { immediate: true },
);
/** The skeleton and the spinner wait like every loading part. */
const waitingFirst = useAfterDelay(() => status.value === "pending");
const rows = computed(() => [
  ...(runsOf(first.value)?.items ?? []),
  ...more.value,
]);
const loading = ref(false);
const loadingMore = useAfterDelay(() => loading.value);
const moreError = ref(false);
async function loadMore(): Promise<void> {
  if (cursor.value === null || loading.value) return;
  loading.value = true;
  moreError.value = false;
  try {
    const page = await queryClient.fetchQuery({
      ...listPipelineRunsOptions({
        path: { environmentId: props.environmentId },
        query: { limit: PAGE_SIZE, cursor: cursor.value, ...props.query },
      }),
      staleTime: 0,
    });
    const next = runsOf(page);
    if (next !== null) {
      more.value = [...more.value, ...next.items];
      cursor.value = next.nextCursor;
    }
  } catch {
    moreError.value = true;
  } finally {
    loading.value = false;
  }
}
</script>

<template>
  <div class="p-2" data-testid="pipeline-group-runs">
    <ViewError v-if="error" what="the runs of this group" @retry="refresh()" />
    <ListSkeleton v-else-if="waitingFirst && !first" :rows="3" />
    <PipelineRunList v-else-if="rows.length > 0" :rows="rows" :row-to="rowTo" />
    <p v-else-if="first" class="p-2 text-sm text-muted-foreground">
      No runs in this group.
    </p>
    <div v-if="cursor !== null" class="flex items-center gap-3 pt-2">
      <Button
        variant="outline"
        size="sm"
        :disabled="loading"
        data-testid="pipeline-group-more"
        @click="loadMore"
      >
        <Loader2Icon
          v-if="loadingMore"
          class="animate-spin motion-reduce:animate-none"
          aria-hidden="true"
        />
        Show more
      </Button>
      <template v-if="moreError">
        <span
          class="text-sm text-destructive"
          data-testid="pipeline-group-more-error"
          >Could not load more runs.</span
        >
        <Button
          variant="outline"
          size="sm"
          data-testid="pipeline-group-more-retry"
          @click="loadMore"
        >
          Try again
        </Button>
      </template>
    </div>
  </div>
</template>
