<script setup lang="ts">
/**
 * The body of the trace split: the received-spans notes, the gantt (`TraceTimeline`) and the tree on
 * the left and the selected span on the right from `lg` (stacked below it). The selected span is the
 * one of the URL, else the root, else the first. The columns scroll on their own from `lg`.
 */
import { computed } from "vue";
import QueryState from "@/components/app/QueryState.vue";
import SpanMetadata from "@/components/traces/SpanMetadata.vue";
import TraceTimeline from "@/components/traces/TraceTimeline.vue";
import TraceTree from "@/components/traces/TraceTree.vue";
import TraceScores from "@/components/scores/TraceScores.vue";
import ViewError from "@/components/views/ViewError.vue";
import { formatDateTime } from "@/lib/format";
import type { TraceDetail } from "@/generated/api/types.gen";

const props = defineProps<{
  /** The trace; `undefined` while it loads or when the read failed. */
  data: TraceDetail | undefined;
  /** The trace is on its way (or the environment is). */
  pending: boolean;
  /** A failure of the whole panel (a ref that names no trace, the environment): a 404 page. */
  failure: unknown;
  /** The read of the trace failed: shown inline with Retry. */
  error: unknown;
  /** Ref of the span the URL selects. */
  span?: string;
  projectId: string;
  environmentId: string;
}>();
const emit = defineEmits<{ select: [spanRef: string]; retry: [] }>();
const selected = computed(() => {
  const spans = props.data?.spans ?? [];
  return (
    spans.find((s) => s.spanRef === props.span) ??
    spans.find((s) => s.parentSpanId === null) ??
    spans[0] ??
    null
  );
});
</script>

<template>
  <QueryState :pending="pending" :error="failure" @retry="emit('retry')">
    <div class="flex min-w-0 flex-col lg:h-full" data-testid="trace-detail">
      <ViewError
        v-if="error"
        class="m-3"
        what="the trace"
        @retry="emit('retry')"
      />
      <template v-else-if="data">
        <div
          class="flex shrink-0 flex-wrap items-center gap-x-4 gap-y-0.5 border-b border-border px-3 py-1.5 text-xs text-muted-foreground"
        >
          <span
            >This view shows received spans; it does not infer
            completeness.</span
          >
          <span
            >Last received:
            {{ formatDateTime(data.summary.lastReceivedAt) }}</span
          >
          <span
            v-if="data.truncated"
            class="text-warning"
            data-testid="trace-truncated"
            >This view is limited to 1,000 received spans.</span
          >
          <span
            v-if="data.missingParentCount"
            class="text-warning"
            data-testid="trace-missing-parents"
            >{{
              data.missingParentCount === 1
                ? "1 span has"
                : `${data.missingParentCount} spans have`
            }}
            missing parents.</span
          >
        </div>
        <details
          :key="data.summary.traceId"
          class="shrink-0 border-b border-border"
          data-testid="trace-scores"
        >
          <summary
            class="cursor-pointer px-3 py-1.5 text-sm font-medium outline-none focus-visible:ring-3 focus-visible:ring-ring/50 focus-visible:ring-inset"
            data-testid="trace-scores-toggle"
          >
            Scores
            <span class="text-muted-foreground tabular-nums"
              >{{ data.scores.length
              }}{{ data.scoresTruncated ? "+" : "" }}</span
            >
          </summary>
          <div class="max-h-64 overflow-auto px-3">
            <TraceScores
              :project-id="projectId"
              :environment-id="environmentId"
              :trace-id="data.summary.traceId"
              :trace-ref="data.summary.traceRef"
            />
          </div>
        </details>
        <div
          class="grid min-w-0 lg:min-h-0 lg:flex-1 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]"
        >
          <div class="min-w-0 lg:overflow-auto lg:border-r lg:border-border">
            <TraceTimeline
              :spans="data.spans"
              :selected="selected?.spanRef ?? ''"
              @select="emit('select', $event)"
            />
            <TraceTree
              :spans="data.spans"
              :selected="selected?.spanRef ?? ''"
              @select="emit('select', $event)"
            />
          </div>
          <div class="min-w-0 lg:overflow-auto">
            <SpanMetadata
              v-if="selected"
              :span="selected"
              :spans="data.spans"
              :links="data.links"
              @select="emit('select', $event)"
            />
          </div>
        </div>
      </template>
    </div>
  </QueryState>
</template>
