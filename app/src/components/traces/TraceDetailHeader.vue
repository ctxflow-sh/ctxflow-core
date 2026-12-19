<script setup lang="ts">
/**
 * One line for the header of the trace split: the trace name, that it is observed, its counts, the
 * turns and pipeline runs it links to and a button that copies the trace id.
 */
import { computed } from "vue";
import { RouterLink } from "vue-router";
import { turnLabel } from "#shared/display-name";
import CopyId from "@/components/app/CopyId.vue";
import { Badge } from "@/components/ui/badge";
import { formatMs, MS_ELAPSED, plural } from "@/lib/format";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { OBSERVED_HINT, type PathOf } from "@/lib/trace-links";
import type { TraceDetail } from "@/generated/api/types.gen";

const props = defineProps<{ data: TraceDetail; pathOf: PathOf }>();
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
    : formatMs(props.data.summary.durationMs, MS_ELAPSED),
);
</script>

<template>
  <div
    class="flex min-w-0 flex-1 items-center gap-x-3 overflow-x-auto whitespace-nowrap"
    data-testid="trace-summary"
  >
    <h2
      class="max-w-[40%] min-w-32 shrink-0 truncate text-sm font-semibold"
      :title="data.summary.name"
    >
      {{ data.summary.name }}
    </h2>
    <Badge variant="soft" class="shrink-0">Observed trace</Badge
    ><InfoPopover
      label="observed traces"
      :text="OBSERVED_HINT"
      testid="trace-observed-info"
    />
    <span class="shrink-0 text-muted-foreground tabular-nums"
      >{{ plural(data.summary.spanCount, "span") }} ·
      {{ plural(data.summary.errorCount, "error") }}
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
    <CopyId
      icon
      :value="data.summary.traceId"
      :label="`trace ID ${data.summary.traceId}`"
      testid="copy-trace-id"
    />
  </div>
</template>
