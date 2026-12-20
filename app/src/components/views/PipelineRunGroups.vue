<script setup lang="ts">
/**
 * The grouped run list: one row per group with its runs, failed runs, runs with inputs not
 * through and the start of its newest run. A group opens to its runs. A run can be in several worker groups.
 */
import { useId } from "vue";
import { ChevronRight } from "@lucide/vue";
import type { RouteLocationRaw } from "vue-router";
import type { PipelineGroupBy } from "#shared/pipelines";
import type {
  ListPipelineRunsData,
  AnalyticsPipelineRunGroup as PipelineRunGroup,
  AnalyticsPipelineRunSummary as PipelineRunSummary,
} from "@/generated/api/types.gen";
import PipelineGroupRuns from "@/components/views/PipelineGroupRuns.vue";
import { formatDateTime, plural } from "@/lib/format";
import { NOT_THROUGH_HINT } from "@/lib/pipeline-list";

type PipelinesQuery = ListPipelineRunsData["query"];

const props = defineProps<{
  groups: PipelineRunGroup[];
  groupBy: PipelineGroupBy;
  /** Keys of the open groups. */
  open: readonly string[];
  environmentId: string;
  /** Filters and range of the API, as the list uses them. */
  query: Omit<PipelinesQuery, "limit" | "cursor" | "group" | "groupBy">;
  rowTo: (row: PipelineRunSummary) => RouteLocationRaw;
}>();
defineEmits<{ toggle: [key: string] }>();

const uid = useId();
const bodyId = (key: string): string => `pipeline-group-${uid}-${key}`;
const queryOf = (key: string) => ({
  ...props.query,
  groupBy: props.groupBy,
  group: key,
});
</script>

<template>
  <ul
    class="divide-y divide-border"
    data-testid="pipeline-groups"
    :data-group-by="groupBy"
  >
    <li
      v-for="g in groups"
      :key="g.key"
      data-testid="pipeline-group"
      :data-group-key="g.key"
    >
      <button
        type="button"
        class="flex w-full flex-wrap items-center gap-x-4 gap-y-1 px-3 py-1.5 text-left text-[13px] outline-none hover:bg-accent/40 focus-visible:bg-accent/40"
        :aria-expanded="open.includes(g.key)"
        :aria-controls="bodyId(g.key)"
        data-testid="pipeline-group-toggle"
        @click="$emit('toggle', g.key)"
      >
        <ChevronRight
          :class="[
            'size-4 shrink-0 text-muted-foreground transition-transform',
            open.includes(g.key) ? 'rotate-90' : '',
          ]"
          aria-hidden="true"
        />
        <span
          class="min-w-0 flex-1 basis-40 truncate font-medium"
          data-testid="pipeline-group-name"
          >{{ g.label }}</span
        >
        <span
          class="text-xs text-muted-foreground tabular-nums"
          data-testid="pipeline-group-runs-count"
          >{{ plural(g.runs, "run") }}</span
        >
        <span
          v-if="g.failedRuns > 0"
          class="text-xs text-destructive tabular-nums"
          data-testid="pipeline-group-failed"
          >{{ g.failedRuns }} failed</span
        >
        <span
          v-if="g.notThroughRuns > 0"
          class="text-xs text-muted-foreground tabular-nums"
          data-testid="pipeline-group-not-through"
          :title="NOT_THROUGH_HINT"
          >{{ g.notThroughRuns }} with inputs that did not get through<span
            class="sr-only"
            >. {{ NOT_THROUGH_HINT }}</span
          ></span
        >
        <span
          class="text-xs text-muted-foreground tabular-nums"
          data-testid="pipeline-group-last"
          >last {{ formatDateTime(g.lastStartedAt) }}</span
        >
      </button>
      <div
        v-if="open.includes(g.key)"
        :id="bodyId(g.key)"
        class="border-t border-dashed border-border bg-muted/20"
      >
        <PipelineGroupRuns
          :environment-id="environmentId"
          :query="queryOf(g.key)"
          :row-to="rowTo"
        />
      </div>
    </li>
  </ul>
</template>
