<script setup lang="ts">
import { RouterLink } from "vue-router";
import { computed } from "vue";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { Copy } from "@lucide/vue";
import { useClipboard } from "@vueuse/core";
import {
  formatDateTime,
  formatMs,
  MS_ELAPSED,
  spanStatusText,
} from "@/lib/format";
import type {
  TraceLinks,
  TraceSpanSummary as SpanSummary,
} from "@/generated/api/types.gen";
const props = defineProps<{
  span: SpanSummary;
  spans: SpanSummary[];
  links: TraceLinks;
}>();
const pathOf = useEnvPathOf();
const turn = computed(() =>
  props.links.turns.find((t) => t.spanRef === props.span.spanRef),
);
const run = computed(() =>
  props.links.steps.find((s) => s.spanRef === props.span.spanRef),
);
const emit = defineEmits<{ select: [ref: string] }>();
const parent = computed(() =>
  props.spans.find(
    (s) =>
      s.spanId === props.span.parentSpanId && s.spanId !== props.span.spanId,
  ),
);
const children = computed(() =>
  props.spans.filter(
    (s) =>
      s.parentSpanId === props.span.spanId && s.spanId !== props.span.spanId,
  ),
);
const { copy } = useClipboard();
const facts = computed(() => [
  ["Service", props.span.serviceName ?? "—"],
  ["Status", spanStatusText(props.span.status)],
  ["Kind", props.span.kind],
  [
    "Scope",
    [props.span.scopeName, props.span.scopeVersion]
      .filter(Boolean)
      .join(" · ") || "—",
  ],
  ["Received", formatDateTime(props.span.receivedAt)],
  [
    "Started",
    props.span.startedAt ? formatDateTime(props.span.startedAt) : "—",
  ],
  ["Ended", props.span.endedAt ? formatDateTime(props.span.endedAt) : "—"],
  [
    "Duration",
    props.span.durationMs === null
      ? "—"
      : formatMs(props.span.durationMs, MS_ELAPSED),
  ],
  ["Parent span ID", props.span.parentSpanId ?? "—"],
]);
</script>
<template>
  <section class="min-w-0 border-b border-border p-3" data-testid="span-detail">
    <p class="text-xs font-medium text-muted-foreground uppercase">
      Selected span
    </p>
    <h2 class="mt-1 break-all font-semibold">{{ span.name || "—" }}</h2>
    <div class="mt-3 flex flex-wrap gap-3 text-xs">
      <button
        class="flex items-center gap-1 rounded text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
        :aria-label="`Copy trace ID ${span.traceId}`"
        data-testid="copy-trace-id"
        @click="copy(span.traceId)"
      >
        <Copy class="size-4" /> Copy trace ID</button
      ><button
        class="flex items-center gap-1 rounded text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
        :aria-label="`Copy span ID ${span.spanId}`"
        data-testid="copy-span-id"
        @click="copy(span.spanId)"
      >
        <Copy class="size-4" /> Copy span ID
      </button>
      <RouterLink
        v-if="turn"
        :to="pathOf(`turns/${turn.ref}`)"
        class="rounded text-primary hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
        data-testid="span-turn-link"
        >Open turn</RouterLink
      >
      <RouterLink
        v-if="run"
        :to="pathOf(`pipelines/${encodeURIComponent(run.runRef)}`)"
        class="rounded text-primary hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
        data-testid="span-run-link"
        >Open pipeline run</RouterLink
      >
      <LedgerSeqLink :seq="span.ledgerSeq" testid="span-ledger-link" />
    </div>
    <dl class="mt-4 divide-y text-sm">
      <div
        v-for="[label, value] in facts"
        :key="label"
        class="grid grid-cols-[7rem_minmax(0,1fr)] gap-3 py-2"
      >
        <dt class="text-muted-foreground">{{ label }}</dt>
        <dd class="min-w-0 break-all">{{ value }}</dd>
      </div>
    </dl>
    <div v-if="parent || children.length" class="mt-4 border-t pt-3 text-sm">
      <p class="mb-2 text-xs font-medium text-muted-foreground uppercase">
        Related spans
      </p>
      <button
        v-if="parent"
        type="button"
        class="block max-w-full truncate rounded text-primary hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
        :title="parent.name"
        @click="emit('select', parent.spanRef)"
      >
        Parent: {{ parent.name }}
      </button>
      <button
        v-for="child in children"
        :key="child.spanRef"
        type="button"
        class="block max-w-full truncate rounded text-primary hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
        :title="child.name"
        @click="emit('select', child.spanRef)"
      >
        Child: {{ child.name }}
      </button>
    </div>
  </section>
</template>
