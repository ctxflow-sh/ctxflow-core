<script setup lang="ts">
/**
 * Details of one span of the live panel, read lazily with the turn procedures the turn page uses
 * (`turns.get`, `turns.text`): model and tokens when the span is the turn root, and tool name,
 * status, retrieved items and input/output when it is a tool call. Nothing is polled.
 */
import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import type { LiveRow } from "@/lib/live-trace";
import { formatScore } from "@/lib/format";
import {
  getTurnOptions,
  getTurnTextOptions,
} from "@/generated/api/@tanstack/vue-query.gen";

const props = defineProps<{
  environmentId: string;
  row: LiveRow;
  /** Ref of the turn the span belongs to (it or an ancestor is a turn root); null when none. */
  turnRef: string | null;
  /** The span is the root of that turn. */
  isTurnRoot: boolean;
}>();

const TEXT_PREVIEW = 400;
const ITEMS_SHOWN = 8;
/** Reselecting a span inside this time does not read again. */
const STALE_MS = 60_000;

const turnQuery = useQuery(
  computed(() => ({
    ...getTurnOptions({
      path: {
        environmentId: props.environmentId,
        turnRef: props.turnRef ?? "",
      },
    }),
    enabled: props.turnRef !== null,
    staleTime: STALE_MS,
  })),
);
const turn = computed(() => turnQuery.data.value ?? null);
const rootTurn = computed(() => (props.isTurnRoot ? turn.value : null));
/** The tool call this span is. */
const call = computed(
  () => turn.value?.toolCalls.find((c) => c.id === props.row.id) ?? null,
);

const textQuery = useQuery(
  computed(() => ({
    ...getTurnTextOptions({
      path: {
        environmentId: props.environmentId,
        turnRef: props.turnRef ?? "",
      },
    }),
    enabled: call.value !== null && props.turnRef !== null,
    staleTime: STALE_MS,
  })),
);
const callText = computed(
  () =>
    textQuery.data.value?.toolCalls.find(
      (t) => t.toolCallId === props.row.id,
    ) ?? null,
);
const failed = computed(() => turnQuery.isError.value);
const textFailed = computed(() => textQuery.isError.value);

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
  <div
    v-if="turnRef !== null"
    class="mt-2 flex flex-col gap-2"
    data-testid="live-trace-span-detail"
  >
    <p
      v-if="failed"
      class="text-xs text-muted-foreground"
      data-testid="live-trace-detail-error"
    >
      Details not available.
    </p>
    <div
      v-else-if="turnQuery.isPending.value"
      class="flex animate-pulse flex-col gap-1.5 motion-reduce:animate-none"
      data-testid="live-trace-detail-loading"
    >
      <div class="h-3 w-1/2 rounded bg-muted" />
      <div class="h-3 w-2/3 rounded bg-muted" />
    </div>
    <template v-else>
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
          <dd class="font-mono text-xs break-all">{{ call.toolName }}</dd>
          <dt v-if="call.serverName" class="text-xs text-muted-foreground">
            MCP server
          </dt>
          <dd v-if="call.serverName" class="font-mono text-xs break-all">
            {{ call.serverName }}
          </dd>
        </template>
        <template v-if="textFailed">
          <dt class="text-xs text-muted-foreground">Input / output</dt>
          <dd
            class="text-xs text-muted-foreground"
            data-testid="live-trace-text-error"
          >
            Tool input/output not available.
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
        v-if="call !== null && call.contextItems.length > 0"
        data-testid="live-trace-items"
      >
        <p class="mb-1 text-xs text-muted-foreground">
          Retrieved items ({{ call.contextItems.length
          }}{{ call.contextItemsTruncated ? "+" : "" }})
        </p>
        <ul class="flex flex-col gap-0.5">
          <li
            v-for="item in call.contextItems.slice(0, ITEMS_SHOWN)"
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
    </template>
  </div>
</template>
