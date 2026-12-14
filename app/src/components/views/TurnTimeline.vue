<script setup lang="ts">
import { ref, computed, nextTick } from "vue";
/**
 * The body of a turn: Context (one row per chunk delivered to the model), Tools (one row per call) and the
 * answer in one line. The detail of each row is behind it; what the environment does not
 * measure is one plain line, never an empty list that reads as "none".
 */

import { useRoute, useRouter, RouterLink } from "vue-router";
import type { TurnDetail } from "#shared/agent-read";
import { Badge } from "@/components/ui/badge";
import AnswerLine from "@/components/views/AnswerLine.vue";
import CallActivityLines from "@/components/views/CallActivityLines.vue";
import CallRows from "@/components/views/CallRows.vue";
import ChunkRows from "@/components/views/ChunkRows.vue";
import LineageGraph from "@/components/views/LineageGraph.vue";
import OperationLine from "@/components/views/OperationLine.vue";
import ProvenanceSheet from "@/components/views/ProvenanceSheet.vue";
import PlainUnavailable from "@/components/views/PlainUnavailable.vue";
import type { MissingSignal } from "@/components/views/UnavailableBanner.vue";
import { ISSUES } from "@/lib/issues";
import { environmentPath } from "@/lib/nav";
import { spanTo } from "@/lib/trace-links";
import {
  formatMs,
  hasActivity,
  lowNoRetrieval,
  type CallRow,
} from "@/lib/turn-view";
import type { TurnText } from "#shared/turn-text";
import {
  DEFAULT_TEXT_SETTINGS,
  callTexts,
  type TextsOf,
} from "@/lib/turn-text";

const props = defineProps<{
  turn: TurnDetail;
  /** The calls of the turn (see `callRows`). */
  calls: CallRow[];
  /** Signals missing for each part, empty when the part is available. */
  missing: {
    tools: MissingSignal[];
    retrieval: MissingSignal[];
    /** Source id and version of the chunks; optional. */
    metadata?: MissingSignal[];
  };
  /** Ref of a chunk open on load (deep link). */
  openChunk?: string | null;
  /** Id of a call open on load (deep link). */
  openCall?: string | null;
  /** The texts of the turn: undefined while loading, null when they failed; absent: not shown. */
  text?: { value: TurnText | null | undefined };
}>();

const textSettings = computed(() => {
  const t = props.text?.value;
  return t
    ? { storeText: t.storeText, retentionDays: t.retentionDays }
    : DEFAULT_TEXT_SETTINGS;
});
/** The text of every call row, matched once. */
const byCall = computed(() => {
  const t = props.text?.value;
  return t ? callTexts(t, props.calls) : t;
});
function callRowTexts(): TextsOf<ReturnType<typeof callTexts>> | undefined {
  if (props.text === undefined) return undefined;
  return { values: byCall.value, settings: textSettings.value };
}
function chunkTexts(r: CallRow) {
  if (props.text === undefined) return undefined;
  const all = byCall.value;
  return {
    values:
      all === undefined || all === null
        ? all
        : (all.get(r.id)?.items ?? new Map()),
    settings: textSettings.value,
  };
}
const answerTexts = computed(() => {
  if (props.text === undefined) return undefined;
  const t = props.text.value;
  return {
    values:
      t === undefined || t === null
        ? t
        : { prompt: t.prompt, answer: t.answer },
    settings: textSettings.value,
  };
});

/** Chunk the reader picked in the lineage graph; opens its row in the list and takes the focus. */
const picked = ref<string | null>(null);
async function pickChunk(ref: string): Promise<void> {
  // A second pick of the same chunk still opens it: the list reacts to a change of the prop.
  picked.value = null;
  await nextTick();
  picked.value = ref;
  await nextTick();
  await nextTick();
  document
    .querySelector<HTMLElement>(
      `[data-testid="chunk-row"][data-ref="${CSS.escape(ref)}"] [data-testid="chunk-toggle"]`,
    )
    ?.focus();
}

/**
 * The chain of an item: `?chain=<spanRef>:<rank>` names the tool call and the rank of the
 * item, so the link opens the same sheet after a reload or a replay.
 */
const route = useRoute();
const router = useRouter();
const projectId = String(route.params.id);
const environmentId = String(route.params.environmentId);
const pathOf = (segment: string): string =>
  environmentPath(projectId, environmentId, segment);
const chain = computed(() => {
  const raw = route.query.chain;
  const value = typeof raw === "string" ? raw : "";
  const at = value.lastIndexOf(":");
  const rank = Number(value.slice(at + 1));
  return at > 0 && Number.isInteger(rank) && rank >= 0
    ? { call: value.slice(0, at), rank }
    : null;
});
/** The span of the call that holds the items of a retrieval row. */
const callOf = (r: CallRow): string | null =>
  (r.spans.find((s) => s.contextItems.length > 0) ?? r.spans[0])?.spanRef ??
  null;
const chainName = computed(() => {
  const c = chain.value;
  const row = c === null ? undefined : retrievalsOf(c.call, c.rank);
  return row === undefined
    ? "the item"
    : [row.document, row.ordinal].filter((p) => p !== null).join(" · ");
});
function retrievalsOf(call: string, rank: number) {
  return props.calls
    .filter((r) => callOf(r) === call)
    .flatMap((r) => r.chunks)
    .find((x) => x.item.rank === rank);
}
function showChain(r: CallRow, rank: number): void {
  const call = callOf(r);
  if (call === null) return;
  void router.replace({
    query: { ...route.query, chain: `${call}:${rank}` },
  });
}
function setChainOpen(open: boolean): void {
  if (open) return;
  const rest = { ...route.query };
  delete rest.chain;
  void router.replace({ query: rest });
}

const retrievals = computed(() => props.calls.filter((c) => c.retrieval));
/** Tool calls by the server's definition: a native retrieval tool is here and in the context. */
const tools = computed(() => props.calls.filter((c) => c.tool));
/** Failed calls that are neither a retrieval row nor a tool (a rerank): listed with the retrievals. */
const failedOthers = computed(() =>
  props.calls.filter((c) => !c.tool && !c.retrieval && c.status === "failed"),
);
const hasChunks = computed(() =>
  retrievals.value.some((r) => r.chunks.length > 0),
);
/** HTTP calls that carried model calls, folded in one line. */
const modelTransportCalls = computed(() =>
  props.turn.modelTransport.reduce((n, m) => n + m.operations.length, 0),
);
/** The server's verdict: the turn answered without retrieving where it should have. */
const noRetrieval = computed(
  () => (props.turn.omissionsByKind.no_retrieval ?? 0) > 0,
);
/** Used tools but no retrieval: listed with low confidence, neutral, not counted. */
const lowRetrieval = computed(() => lowNoRetrieval(props.turn));
</script>

<template>
  <div class="flex flex-col gap-6" data-testid="timeline">
    <section aria-labelledby="turn-context" data-testid="turn-context">
      <h2
        id="turn-context"
        class="mb-2 flex flex-wrap items-baseline gap-x-2 text-sm font-medium"
      >
        Context delivered
        <span
          v-for="r in [...retrievals, ...failedOthers]"
          :key="r.id"
          class="font-normal text-muted-foreground tabular-nums"
          data-testid="retrieval-call"
          :data-status="r.status"
          >· {{ r.name
          }}<span v-if="r.status === 'failed'" class="text-destructive">
            · Failed</span
          ><template v-if="r.durationMs !== null">
            · {{ formatMs(r.durationMs) }}</template
          ></span
        >
      </h2>
      <PlainUnavailable
        v-if="missing.retrieval.length > 0"
        text="Retrieval is not measured here. It needs the retrieval spans of the agent."
        label="retrieval"
        testid="unavailable-retrieval"
        :missing="missing.retrieval"
      />
      <template v-else-if="retrievals.length > 0">
        <LineageGraph
          :turn="turn"
          :calls="calls"
          list-href="#context-list"
          @open-chunk="pickChunk"
        />
        <ChunkRows
          v-for="(r, i) in retrievals"
          :id="i === 0 ? 'context-list' : undefined"
          :key="r.id"
          :rows="r.chunks"
          :default-open="picked ?? openChunk ?? null"
          :texts="chunkTexts(r)"
          chainable
          @chain="(rank) => showChain(r, rank)"
        />
        <ProvenanceSheet
          v-if="chain"
          :open="true"
          :environment-id="environmentId"
          :turn-ref="turn.ref"
          :call="chain.call"
          :rank="chain.rank"
          :name="chainName"
          :turn-to="
            (ref) => environmentPath(projectId, environmentId, `turns/${ref}`)
          "
          :run-to="
            (ref) =>
              environmentPath(projectId, environmentId, `pipelines/${ref}`)
          "
          @update:open="setChainOpen"
        />
        <p
          v-if="retrievals.some((r) => r.truncated)"
          class="mt-2 text-xs text-muted-foreground"
          data-testid="chunks-truncated"
        >
          Only the first chunks of a long result are shown.
        </p>
        <PlainUnavailable
          v-if="hasChunks && (missing.metadata?.length ?? 0) > 0"
          class="mt-2"
          text="Document names and versions are not measured here."
          label="document names and versions"
          testid="unavailable-metadata"
          :missing="missing.metadata"
        />
      </template>
      <p
        v-else-if="!noRetrieval"
        class="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-muted-foreground"
        data-testid="no-retrieval-call"
      >
        No retrieval call in this turn.
        <template v-if="lowRetrieval !== null">
          <Badge variant="outline" data-testid="no-retrieval-low-confidence"
            >Low confidence</Badge
          >
          <span data-testid="no-retrieval-low-reason">{{
            lowRetrieval.reason
          }}</span>
        </template>
      </p>
      <p
        v-else
        class="flex items-center gap-2 rounded-lg border border-warning/40 bg-warning/5 px-3 py-2.5 text-sm sm:px-4"
        data-testid="no-retrieval"
      >
        <component
          :is="ISSUES['missing-retrieval'].icon"
          class="size-4 shrink-0 text-warning"
          aria-hidden="true"
        />
        <span>The agent answered without retrieving context.</span>
      </p>
    </section>

    <section
      v-if="missing.tools.length > 0 || tools.length > 0"
      aria-labelledby="turn-tools"
      data-testid="turn-tools"
    >
      <h2 id="turn-tools" class="mb-2 text-sm font-medium">Tools</h2>
      <PlainUnavailable
        v-if="missing.tools.length > 0"
        text="Tool calls are not measured here. It needs the tool spans of the agent."
        label="tool calls"
        testid="unavailable-tools"
        :missing="missing.tools"
      />
      <CallRows
        v-else
        :rows="tools"
        :default-open="openCall ?? null"
        :texts="callRowTexts()"
      />
    </section>

    <section
      v-if="
        hasActivity(turn.outsideTool) || turn.outsideTool.transport.length > 0
      "
      aria-labelledby="turn-outside-tool"
      data-testid="turn-outside-tool"
    >
      <h2 id="turn-outside-tool" class="mb-2 text-sm font-medium">
        Outside a tool
      </h2>
      <div class="rounded-lg border border-border bg-card px-3 py-1 sm:px-4">
        <CallActivityLines :activity="turn.outsideTool" />
      </div>
    </section>

    <details
      v-if="turn.protocolCalls.count > 0"
      class="rounded-lg border border-border bg-card px-3 py-2 text-sm sm:px-4"
      data-testid="turn-protocol-calls"
    >
      <summary class="cursor-pointer" data-testid="protocol-calls-summary">
        {{ turn.protocolCalls.count }}
        {{
          turn.protocolCalls.count === 1 ? "protocol call" : "protocol calls"
        }}
        ({{ turn.protocolCalls.methods.join(", ") }})
      </summary>
      <ul class="mt-2 divide-y divide-border/60">
        <OperationLine
          v-for="op in turn.protocolCalls.operations"
          :key="op.id"
          :op="op"
        />
      </ul>
    </details>

    <details
      v-if="turn.modelTransport.length > 0"
      class="rounded-lg border border-border bg-card px-3 py-2 text-sm sm:px-4"
      data-testid="turn-model-transport"
    >
      <summary class="cursor-pointer" data-testid="model-transport-summary">
        model transport · {{ modelTransportCalls }}
        {{ modelTransportCalls === 1 ? "call" : "calls" }}
      </summary>
      <ul class="mt-2 divide-y divide-border/60">
        <template v-for="m in turn.modelTransport" :key="m.llmCallRef">
          <li class="py-1.5 text-xs">
            <RouterLink
              :to="spanTo(pathOf, m.llmCall)"
              class="text-primary underline-offset-2 hover:underline"
              data-testid="llm-span-link"
              >View model call span</RouterLink
            >
          </li>
          <OperationLine v-for="op in m.operations" :key="op.id" :op="op" />
        </template>
      </ul>
    </details>

    <AnswerLine :turn="turn" :texts="answerTexts" />
  </div>
</template>
