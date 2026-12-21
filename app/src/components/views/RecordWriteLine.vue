<script setup lang="ts">
/**
 * One record a tool, or "Outside a tool", wrote: `wrote orders · 1003 v8`. It opens the write
 * behind it: the `data.write` span (outcome, time, writer), the records that span wrote, the steps
 * around it and under it, a link to the span, the chain of the record version and a link to the record page.
 */

import { ref, computed, useId } from "vue";
import { useRoute, RouterLink } from "vue-router";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { ChevronRight } from "@lucide/vue";
import { displayName } from "#shared/display-name";
import ProvenanceSheet from "@/components/views/ProvenanceSheet.vue";
import { spanTo } from "@/lib/trace-links";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import { formatMs } from "@/lib/format";
import { recordText, writeText } from "@/lib/turn-view";
import type {
  AnalyticsRecordWriteBody as RecordWriteView,
  AnalyticsStepSummaryBody as StepSummary,
} from "@/generated/api/types.gen";

const props = defineProps<{
  w: RecordWriteView;
  /** The records of the same `data.write` span, this one included. */
  siblings: RecordWriteView[];
}>();

const route = useRoute();
const pathOf = useEnvPathOf();
const environmentId = String(route.params.environmentId);
const open = ref(false);
const chainOpen = ref(false);
const uid = useId();
const detailId = `record-write-detail-${uid}`;

/** The step name people read: `ctxflow.step.name` as declared, `data.write` as "record write". */
const stepLabel = (s: StepSummary): string =>
  displayName({ kind: "step", name: s.name }).label;
const duration = (s: StepSummary): string =>
  s.durationMs === null ? "" : formatMs(s.durationMs);

/** Steps in trace order: around, the write itself, inside; each with its indent. */
const chain = computed(() => {
  const around = props.w.steps.filter((s) => s.relation === "around");
  const inside = props.w.steps.filter((s) => s.relation === "inside");
  const own = props.w.write;
  return {
    show: props.w.steps.length > 0,
    rows: [
      ...around.map((s) => ({
        step: s,
        level: s.depth,
        relation: "around" as const,
      })),
      ...(own === null
        ? []
        : [{ step: own, level: around.length, relation: "write" as const }]),
      ...inside.map((s) => ({
        step: s,
        level: around.length + 1 + s.depth,
        relation: "inside" as const,
      })),
    ],
  };
});

/** The record version this line wrote; a write with no version starts from every version of the record. */
const start = computed(() => ({
  start: "artifact" as const,
  kind: "record",
  ref: props.w.sourceId,
  ...(props.w.version === null ? {} : { version: `v:${props.w.version}` }),
}));
</script>

<template>
  <li
    class="text-sm"
    data-testid="record-write"
    :data-record="w.sourceId"
    :data-version="w.version ?? ''"
    :data-writer="w.writer"
  >
    <button
      type="button"
      class="flex w-full items-center justify-between gap-3 py-1.5 text-left outline-none hover:text-foreground focus-visible:underline"
      :aria-expanded="open"
      :aria-controls="detailId"
      data-testid="record-write-toggle"
      @click="open = !open"
    >
      <span class="min-w-0 [overflow-wrap:anywhere]">{{ writeText(w) }}</span>
      <ChevronRight
        :class="[
          'size-4 shrink-0 text-muted-foreground transition-transform',
          open ? 'rotate-90' : '',
        ]"
        aria-hidden="true"
      />
    </button>
    <div
      v-if="open"
      :id="detailId"
      class="mb-2 flex flex-col gap-3 rounded-md border border-border bg-muted/30 px-3 py-3 text-xs"
      data-testid="record-write-detail"
    >
      <dl class="flex flex-wrap gap-x-5 gap-y-1 text-muted-foreground">
        <div v-if="w.write !== null" class="flex gap-1.5">
          <dt>Status</dt>
          <dd
            :class="w.write.status === 'failed' ? 'text-destructive' : ''"
            data-testid="record-write-status"
            :data-status="w.write.status"
          >
            {{ w.write.status === "failed" ? "Failed" : "OK" }}
          </dd>
        </div>
        <div v-if="w.write?.durationMs != null" class="flex gap-1.5">
          <dt>Duration</dt>
          <dd class="tabular-nums" data-testid="record-write-duration">
            {{ duration(w.write) }}
          </dd>
        </div>
        <div class="flex gap-1.5">
          <dt>Writer</dt>
          <dd data-testid="record-write-writer">{{ w.writer }}</dd>
        </div>
      </dl>
      <div>
        <h4 class="mb-1 font-medium">Records written</h4>
        <ul class="flex flex-col gap-0.5" data-testid="record-write-records">
          <li
            v-for="r in siblings"
            :key="r.sourceId"
            :class="r === w ? 'font-medium' : 'text-muted-foreground'"
          >
            {{ recordText(r) }}
          </li>
        </ul>
      </div>
      <div v-if="chain.show">
        <h4 class="mb-1 font-medium">Steps</h4>
        <ol
          class="flex flex-col divide-y divide-border/60"
          data-testid="record-write-steps"
        >
          <li
            v-for="(row, i) in chain.rows"
            :key="i"
            class="flex items-baseline justify-between gap-3 py-1"
            :style="{ paddingLeft: `${row.level * 0.75}rem` }"
            data-testid="record-write-step"
            :data-relation="row.relation"
            :data-status="row.step.status"
          >
            <span class="min-w-0 [overflow-wrap:anywhere]">
              <span :class="row.relation === 'write' ? 'font-medium' : ''">{{
                stepLabel(row.step)
              }}</span>
              <span
                v-if="row.step.status === 'failed'"
                class="text-destructive"
              >
                · Failed</span
              >
              <RouterLink
                :to="spanTo(pathOf, row.step.span)"
                class="ml-2 text-primary underline-offset-2 hover:underline"
                >span</RouterLink
              >
              <LedgerSeqLink
                :seq="row.step.span.ledgerSeq"
                label="ledger"
                testid="record-write-step-ledger-link"
                class="ml-2"
              />
            </span>
            <span class="text-muted-foreground tabular-nums">{{
              duration(row.step)
            }}</span>
          </li>
        </ol>
      </div>
      <p class="flex flex-wrap gap-x-4 gap-y-1">
        <RouterLink
          v-if="w.span !== null"
          :to="spanTo(pathOf, w.span)"
          class="text-primary underline-offset-2 hover:underline"
          data-testid="record-write-span-link"
          >View span</RouterLink
        >
        <LedgerSeqLink
          v-if="w.span !== null"
          :seq="w.span.ledgerSeq"
          testid="record-write-ledger-link"
        />
        <button
          type="button"
          class="text-primary underline-offset-2 hover:underline"
          data-testid="record-write-lineage"
          @click="chainOpen = true"
        >
          Lineage
        </button>
        <RouterLink
          :to="{
            path: pathOf('records/detail'),
            query: { source: w.source, id: w.id },
          }"
          class="text-primary underline-offset-2 hover:underline"
          data-testid="record-write-detail-link"
          >Record detail</RouterLink
        >
      </p>
    </div>
    <ProvenanceSheet
      v-if="chainOpen"
      v-model:open="chainOpen"
      :environment-id="environmentId"
      :start="start"
      :name="recordText(w)"
      :turn-to="(ref) => pathOf(`turns/${ref}`)"
      :run-to="(ref) => pathOf(`pipelines/${ref}`)"
    />
  </li>
</template>
