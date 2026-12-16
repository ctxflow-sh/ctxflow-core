<script setup lang="ts">
/**
 * One line for the header of the trace split: the trace name, that it is observed, its counts, the
 * turns and pipeline runs it links to and a button that copies the trace id.
 */
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { Copy } from "@lucide/vue";
import { useClipboard } from "@vueuse/core";
import type { TraceDetail } from "#shared/trace-read";
import { turnLabel } from "#shared/display-name";
import { Badge } from "@/components/ui/badge";
import type { PathOf } from "@/lib/trace-links";

const props = defineProps<{ data: TraceDetail; pathOf: PathOf }>();
const { copy } = useClipboard();
/** The pipeline runs of the steps of the trace, once each. */
const runs = computed(() => {
  const seen = new Map<string, string | null>();
  for (const s of props.data.links.steps)
    if (!seen.has(s.runRef)) seen.set(s.runRef, s.runName);
  return [...seen].map(([runRef, runName]) => ({ runRef, runName }));
});
const duration = computed(() =>
  props.data.summary.durationMs === null
    ? "—"
    : `${props.data.summary.durationMs.toFixed(2)} ms`,
);
</script>

<template>
  <div
    class="flex min-w-0 flex-1 items-center gap-x-3 overflow-x-auto whitespace-nowrap"
    data-testid="trace-summary"
  >
    <h2
      class="min-w-0 truncate text-sm font-semibold"
      :title="data.summary.name"
    >
      {{ data.summary.name }}
    </h2>
    <Badge variant="soft" class="shrink-0">Observed trace</Badge>
    <span class="shrink-0 text-muted-foreground tabular-nums"
      >{{ data.summary.spanCount }} spans · {{ data.summary.errorCount }} errors
      · {{ duration }}</span
    >
    <span
      v-if="data.links.turns.length"
      class="flex shrink-0 items-center gap-1.5"
      data-testid="trace-turns"
    >
      <span class="text-muted-foreground">Turns</span>
      <RouterLink
        v-for="t in data.links.turns"
        :key="t.ref"
        :to="pathOf(`turns/${t.ref}`)"
        class="text-primary underline-offset-2 hover:underline"
        data-testid="trace-turn-link"
        >{{ turnLabel(t.seq) }}</RouterLink
      >
    </span>
    <span
      v-if="runs.length"
      class="flex shrink-0 items-center gap-1.5"
      data-testid="trace-runs"
    >
      <span class="text-muted-foreground">Runs</span>
      <RouterLink
        v-for="r in runs"
        :key="r.runRef"
        :to="pathOf(`pipelines/${r.runRef}`)"
        class="text-primary underline-offset-2 hover:underline"
        data-testid="trace-run-link"
        >{{ r.runName ?? "Pipeline run" }}</RouterLink
      >
    </span>
    <button
      type="button"
      class="shrink-0 rounded text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
      :aria-label="`Copy trace ID ${data.summary.traceId}`"
      :title="data.summary.traceId"
      data-testid="copy-trace-id"
      @click="copy(data.summary.traceId)"
    >
      <Copy class="size-3.5" aria-hidden="true" />
    </button>
  </div>
</template>
