<script setup lang="ts">
/** The facts of one received span of the turn, and the link to it in the trace explorer. */
import { computed } from "vue";
import { RouterLink } from "vue-router";
import CopyId from "@/components/app/CopyId.vue";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { formatDateTime, formatMs, MS_ELAPSED } from "@/lib/format";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import { spanTo } from "@/lib/trace-links";
import type { TraceSpanSummary as SpanSummary } from "@/generated/api/types.gen";

const props = defineProps<{
  span: SpanSummary;
  /** The spans of the turn: the parent's name and the children are read from them. */
  spans: SpanSummary[];
}>();
const pathOf = useEnvPathOf();
const byId = computed(() => new Map(props.spans.map((s) => [s.spanId, s])));
const parentName = computed(() =>
  props.span.parentSpanId === null
    ? "—"
    : (byId.value.get(props.span.parentSpanId)?.name ?? "—"),
);
const childCount = computed(
  () => props.spans.filter((s) => s.parentSpanId === props.span.spanId).length,
);
const facts = computed<[string, string][]>(() => [
  ["Service", props.span.serviceName ?? "—"],
  ["Status", props.span.status],
  ["Kind", props.span.kind],
  [
    "Duration",
    props.span.durationMs === null
      ? "—"
      : formatMs(props.span.durationMs, MS_ELAPSED),
  ],
  [
    "Started",
    props.span.startedAt === null ? "—" : formatDateTime(props.span.startedAt),
  ],
  [
    "Scope",
    [props.span.scopeName, props.span.scopeVersion]
      .filter((p) => p !== null && p !== "")
      .join(" · ") || "—",
  ],
  ["Parent", parentName.value],
  ["Child spans", String(childCount.value)],
]);
</script>

<template>
  <div class="flex flex-col gap-2 px-3.5 py-2.5" data-testid="turn-span-detail">
    <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
      <span class="font-medium break-all" data-testid="turn-span-name">{{
        span.name || "Unnamed span"
      }}</span>
      <RouterLink
        :to="spanTo(pathOf, span)"
        class="text-xs text-primary underline-offset-2 hover:underline"
        data-testid="turn-span-trace-link"
        >Open in Traces</RouterLink
      >
      <LedgerSeqLink :seq="span.ledgerSeq" testid="turn-span-ledger-link" />
      <CopyId :value="span.spanId" label="span id" testid="turn-span-id" />
    </div>
    <dl
      class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 text-xs sm:grid-cols-[auto_minmax(0,1fr)_auto_minmax(0,1fr)] lg:grid-cols-[auto_minmax(0,1fr)_auto_minmax(0,1fr)_auto_minmax(0,1fr)_auto_minmax(0,1fr)]"
    >
      <template v-for="[label, value] in facts" :key="label">
        <dt class="text-muted-foreground">{{ label }}</dt>
        <dd
          :class="[
            'min-w-0 break-words tabular-nums',
            label === 'Status' && value === 'error' ? 'text-destructive' : '',
          ]"
        >
          {{ value }}
        </dd>
      </template>
    </dl>
  </div>
</template>
