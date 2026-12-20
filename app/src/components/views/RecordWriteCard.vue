<script setup lang="ts">
/**
 * The detail of one write of a record (the body of the panel of the version history): the turn and
 * tool when the write ran in a turn, where it came from (the request it served and the call above it,
 * outermost first) and the step chain around it (`data.write` between its enclosing steps and the
 * steps under it). Its version, time, writer and outcome are the row of the history.
 */

import { RouterLink } from "vue-router";
import { computed } from "vue";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { ChevronRight } from "@lucide/vue";
import { displayName, turnLabel } from "#shared/display-name";
import OperationLine from "@/components/views/OperationLine.vue";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import { spanTo } from "@/lib/trace-links";
import type { RecordsWriteBody as RecordWrite } from "@/generated/api/types.gen";

const pathOf = useEnvPathOf();
const props = defineProps<{ write: RecordWrite }>();

/** The chain left to right: the enclosing steps, the write itself, the steps under it. */
const chain = computed(() => {
  const step = (x: RecordWrite["stepsAbove"][number]) => ({
    key: x.span.spanRef,
    label: displayName({ kind: "step", name: x.name }).label,
    attempt: x.attempt,
    failed: x.status === "failed",
    own: false,
  });
  return [
    ...props.write.stepsAbove.map(step),
    {
      key: "write",
      label: "Write",
      attempt: null,
      failed: props.write.status === "failed",
      own: true,
    },
    ...props.write.stepsBelow.map(step),
  ];
});
/** `Request POST /api/notes · 200 · notes-api` or `MCP tools/call save_note · notes-mcp`. */
const originText = computed(() => {
  const o = props.write.origin;
  if (o === null) return null;
  const head = [o.method, o.target ?? ""].filter((p) => p !== "").join(" ");
  return [
    o.protocol === "http" ? `Request ${head}` : `MCP ${head}`,
    o.statusCode === null ? "" : String(o.statusCode),
    o.service ?? "",
  ]
    .filter((p) => p !== "")
    .join(" · ");
});
/** The lines of "Called from", outermost first: the request outside the call, or inside it. */
const fromLines = computed(() => {
  const { origin, call } = props.write;
  const lines: ("origin" | "call")[] = call === null ? [] : ["call"];
  if (origin === null) return lines;
  return origin.outsideCall ? ["origin", ...lines] : [...lines, "origin"];
});
</script>

<template>
  <div
    class="flex flex-col gap-3 px-3.5 py-3"
    data-testid="record-write-card"
    :data-version="write.version ?? ''"
    :data-status="write.status ?? 'unknown'"
  >
    <p
      v-if="write.turn !== null"
      class="text-sm text-muted-foreground"
      data-testid="write-turn"
    >
      In
      <RouterLink
        :to="pathOf(`turns/${write.turn.ref}`)"
        class="text-primary underline-offset-2 hover:underline"
        data-testid="write-turn-link"
        >{{ turnLabel(write.turn.seq) }}</RouterLink><template
        v-if="write.turn.tool !== null"
        >, tool
        <span class="text-foreground">{{ write.turn.tool }}</span></template
      ><template v-else>, outside a tool</template>
    </p>

    <div
      v-if="write.call !== null || write.origin !== null"
      data-testid="write-call"
    >
      <p class="text-xs text-muted-foreground">Called from</p>
      <ul>
        <template v-for="line in fromLines" :key="line">
          <li
            v-if="line === 'origin' && write.origin !== null"
            class="flex flex-wrap items-baseline gap-x-2 gap-y-1 py-1.5 text-sm"
            data-testid="write-origin"
            :data-protocol="write.origin.protocol"
            :data-method="write.origin.method"
          >
            <span
              class="min-w-0 [overflow-wrap:anywhere]"
              data-testid="write-origin-text"
              >{{ originText }}</span
            >
            <span
              v-if="write.origin.failed"
              class="text-sm font-medium text-destructive"
              data-testid="write-origin-failed"
              >Failed</span
            >
            <RouterLink
              :to="spanTo(pathOf, write.origin.span)"
              class="text-xs text-primary underline-offset-2 hover:underline"
              data-testid="write-origin-span-link"
              >span</RouterLink
            >
            <LedgerSeqLink
              :seq="write.origin.span.ledgerSeq"
              label="ledger"
              testid="write-origin-ledger-link"
            />
          </li>
          <OperationLine
            v-else-if="line === 'call' && write.call !== null"
            :op="write.call"
          />
        </template>
      </ul>
    </div>

    <div
      v-if="write.stepsAbove.length > 0 || write.stepsBelow.length > 0"
      data-testid="write-steps"
    >
      <p class="mb-1 text-xs text-muted-foreground">Steps</p>
      <ol class="flex flex-wrap items-center gap-y-1 text-sm">
        <li
          v-for="(s, i) in chain"
          :key="s.key"
          class="inline-flex items-center"
        >
          <span
            :class="[
              'inline-flex items-center gap-1 rounded-md border px-2 py-0.5',
              s.own
                ? 'border-primary/50 bg-primary/10 font-medium'
                : 'border-border',
              s.failed ? 'text-destructive' : '',
            ]"
            :data-testid="s.own ? 'write-step-self' : 'write-step'"
          >
            {{ s.label }}
            <span
              v-if="s.attempt !== null"
              class="text-xs text-muted-foreground"
              >attempt {{ s.attempt }}</span
            >
          </span>
          <ChevronRight
            v-if="i < chain.length - 1"
            class="mx-1 size-3.5 text-muted-foreground"
            aria-hidden="true"
          />
        </li>
      </ol>
    </div>
  </div>
</template>
