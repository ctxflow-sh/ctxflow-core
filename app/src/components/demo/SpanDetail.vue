<script setup lang="ts">
/**
 * Details of one span of the live panel, read lazily with the turn procedures the turn page uses
 * (`turns.get`, `turns.text`): model and tokens when the span is the turn root, and tool name,
 * status, retrieved items and input/output when it is a tool call. Nothing is polled.
 */
import { useQueries, useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import type { LiveRow } from "@/lib/live-trace";
import { formatScore } from "@/lib/format";
import { orpc } from "@/lib/orpc";

const props = defineProps<{
  environmentId: string;
  row: LiveRow;
  /** Turns of the followed trace (`traces.get` links); empty for a pipeline run. */
  turns: ReadonlyArray<{ ref: string; spanRef: string }>;
}>();

const TEXT_PREVIEW = 400;
const ITEMS_SHOWN = 8;

const turnQueries = useQueries({
  queries: computed(() =>
    props.turns.map((t) =>
      orpc.envActivity.turns.get.queryOptions({
        input: { environmentId: props.environmentId, turnRef: t.ref },
      }),
    ),
  ),
});
const details = computed(() =>
  turnQueries.value.flatMap((q) => (q.data === undefined ? [] : [q.data])),
);

/** The turn whose root is this span. */
const rootTurn = computed(
  () => details.value.find((d) => d.span.spanRef === props.row.spanRef) ?? null,
);
/** The tool call this span is, and the turn it belongs to. */
const call = computed(() => {
  for (const turn of details.value) {
    const found = turn.toolCalls.find((c) => c.id === props.row.id);
    if (found !== undefined) return { turn: turn.ref, call: found };
  }
  return null;
});

const textQuery = useQuery(
  computed(() => ({
    ...orpc.envActivity.turns.text.queryOptions({
      input: {
        environmentId: props.environmentId,
        turnRef: call.value?.turn ?? "",
      },
    }),
    enabled: call.value !== null,
  })),
);
const callText = computed(
  () =>
    textQuery.data.value?.toolCalls.find(
      (t) => t.toolCallId === props.row.id,
    ) ?? null,
);

const turnFacts = computed<Array<[string, string]>>(() => {
  const t = rootTurn.value;
  if (t === null) return [];
  const facts: Array<[string, string | null]> = [
    ["Model", t.model],
    ["Tokens in", t.tokensIn === null ? null : String(t.tokensIn)],
    ["Tokens out", t.tokensOut === null ? null : String(t.tokensOut)],
  ];
  return facts.flatMap(([k, v]) => (v === null ? [] : [[k, v]]));
});

/** First characters of a stored text, or the reason it is missing. */
function preview(value: { state: string; text: string | null }): string | null {
  if (value.text === null)
    return value.state === "not_received" ? null : value.state;
  return value.text.length > TEXT_PREVIEW
    ? `${value.text.slice(0, TEXT_PREVIEW)}…`
    : value.text;
}
const textRows = computed<Array<[string, string]>>(() => {
  const t = callText.value;
  if (t === null) return [];
  const rows: Array<[string, string | null]> = [
    ["Input", preview(t.input)],
    ["Output", preview(t.output)],
    ["Error", preview(t.error)],
  ];
  return rows.flatMap(([k, v]) => (v === null ? [] : [[k, v]]));
});
</script>

<template>
  <div class="mt-2 flex flex-col gap-2" data-testid="live-trace-span-detail">
    <dl
      v-if="turnFacts.length > 0 || call !== null"
      class="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1"
    >
      <template v-for="[label, value] in turnFacts" :key="label">
        <dt class="text-xs text-muted-foreground">{{ label }}</dt>
        <dd class="font-mono text-xs break-all">{{ value }}</dd>
      </template>
      <template v-if="call !== null">
        <dt class="text-xs text-muted-foreground">Tool</dt>
        <dd class="font-mono text-xs break-all">{{ call.call.toolName }}</dd>
        <dt v-if="call.call.serverName" class="text-xs text-muted-foreground">
          MCP server
        </dt>
        <dd v-if="call.call.serverName" class="font-mono text-xs break-all">
          {{ call.call.serverName }}
        </dd>
      </template>
      <template v-for="[label, value] in textRows" :key="label">
        <dt class="text-xs text-muted-foreground">{{ label }}</dt>
        <dd
          class="font-mono text-xs break-words whitespace-pre-wrap"
          :class="label === 'Error' ? 'text-destructive' : ''"
        >
          {{ value }}
        </dd>
      </template>
    </dl>
    <div
      v-if="call !== null && call.call.contextItems.length > 0"
      data-testid="live-trace-items"
    >
      <p class="mb-1 text-xs text-muted-foreground">
        Retrieved items ({{ call.call.contextItems.length
        }}{{ call.call.contextItemsTruncated ? "+" : "" }})
      </p>
      <ul class="flex flex-col gap-0.5">
        <li
          v-for="item in call.call.contextItems.slice(0, ITEMS_SHOWN)"
          :key="item.rank"
          class="flex items-baseline gap-2 font-mono text-xs"
        >
          <span class="shrink-0 text-muted-foreground">{{ item.rank }}</span>
          <span class="min-w-0 flex-1 break-all">{{
            item.sourceTitle ?? item.ref
          }}</span>
          <span class="shrink-0 text-muted-foreground">{{
            formatScore(item.score)
          }}</span>
        </li>
      </ul>
    </div>
  </div>
</template>
