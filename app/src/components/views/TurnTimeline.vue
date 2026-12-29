<script setup lang="ts">
import { computed } from "vue";
/**
 * The body of a turn: Context (one row per chunk delivered to the model), Tools (one row per call) and the
 * answer in one line. The detail of each row is behind it; what the environment does not
 * measure is one plain line, never an empty list that reads as "none".
 */

import { RouterLink } from "vue-router";
import type {
  AnalyticsTurnDetailBody as TurnDetail,
  AnalyticsTurnText as TurnText,
  AnalyticsTextValue as TextValue,
} from "@/generated/api/types.gen";
import { Badge } from "@/components/ui/badge";
import AnswerLine from "@/components/views/AnswerLine.vue";
import CallActivityLines from "@/components/views/CallActivityLines.vue";
import CallRows from "@/components/views/CallRows.vue";
import ChunkRows from "@/components/views/ChunkRows.vue";
import OperationLine from "@/components/views/OperationLine.vue";
import PlainUnavailable from "@/components/views/PlainUnavailable.vue";
import TurnSelections from "@/components/views/TurnSelections.vue";
import type { MissingSignal } from "@/components/views/UnavailableBanner.vue";
import { DOCS } from "#shared/docs";
import { ISSUES } from "@/lib/issues";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import type { PickedItem } from "@/composables/useTurnSelection";
import { formatMs } from "@/lib/format";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import { spanTo } from "@/lib/trace-links";
import { callSpanRef, nounOf, type CallRow } from "@/lib/turn-rows";
import { hasActivity } from "@/lib/operation-text";
import { itemRows, selectionTrail } from "@/lib/selection-trail";
import { RETRIEVAL_NOT_MEASURED, lowNoRetrieval } from "@/lib/turn-summary";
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
/** One row per list of items: a call can hold several (see `itemRows`). */
const rows = computed(() => itemRows(props.turn, props.calls));
/** The text of every call row, matched once. */
const byCall = computed(() => {
  const t = props.text?.value;
  return t ? callTexts(t, props.calls) : t;
});
function callRowTexts(): TextsOf<ReturnType<typeof callTexts>> | undefined {
  if (props.text === undefined) return undefined;
  return { values: byCall.value, settings: textSettings.value };
}
/** The item texts by list row: the ranks of two lists of one call are not the same items. */
const byList = computed(() => {
  const t = props.text?.value;
  return t ? callTexts(t, rows.value) : t;
});
function chunkTexts(r: CallRow | null) {
  if (props.text === undefined) return undefined;
  const all = byList.value;
  return {
    values:
      all === undefined || all === null
        ? all
        : (all.get(r?.id ?? "")?.items ?? new Map<number, TextValue>()),
    settings: textSettings.value,
  };
}
const pathOf = useEnvPathOf();
const emit = defineEmits<{ pickItem: [item: PickedItem] }>();
/** "Show chain" of a row: the lineage panel opens on that item. */
function showChain(r: CallRow, rank: number): void {
  const call = callSpanRef(r);
  if (call !== null) emit("pickItem", { call, rank });
}

const retrievals = computed(() => rows.value.filter((c) => c.retrieval));
/** Tool calls by the server's definition: a native retrieval tool is here and in the context. */
const tools = computed(() => props.calls.filter((c) => c.tool));
/** Failed calls that are neither a retrieval row nor a tool (a rerank): listed with the retrievals. */
const failedOthers = computed(() =>
  props.calls.filter((c) => !c.tool && !c.retrieval && c.status === "failed"),
);
/** Set when the turn has selection steps: the context then reads as their trail. */
const trail = computed(() => selectionTrail(props.turn, props.calls));
/** A turn with a trail names its calls there. */
const headingCalls = computed(() =>
  trail.value === null ? [...retrievals.value, ...failedOthers.value] : [],
);
/** No item was held, counted or not, and nothing searched: the turn also says it did not retrieve. */
const noSearch = computed(() =>
  trail.value === null
    ? retrievals.value.length === 0
    : trail.value.heading === null &&
      trail.value.searches.length === 0 &&
      trail.value.uncounted === null,
);
/** With steps, "records" when the calls only read records. */
const truncatedNoun = computed(() =>
  trail.value === null
    ? "chunks"
    : nounOf(
        retrievals.value.flatMap((r) => r.chunks),
        2,
      ),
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
/** Evidence of the high-confidence `no_retrieval` omission: the ledger events the verdict rests on. */
const highEvidenceIds = computed(
  () =>
    props.turn.omissions.find(
      (o) => o.kind === "no_retrieval" && o.confidence === "high",
    )?.evidence.evidenceIds ?? [],
);
</script>

<template>
  <div class="flex flex-col gap-5 py-3" data-testid="timeline">
    <section aria-labelledby="turn-context" data-testid="turn-context">
      <h2
        id="turn-context"
        class="mb-2 flex flex-wrap items-baseline gap-x-2 px-3.5 text-sm font-medium"
      >
        Context delivered
        <span
          v-if="trail?.heading && missing.retrieval.length === 0"
          class="font-normal text-muted-foreground tabular-nums"
          >{{ trail.heading }}</span
        >
        <span
          v-for="r in headingCalls"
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
        :text="RETRIEVAL_NOT_MEASURED"
        label="retrieval"
        testid="unavailable-retrieval"
        :missing="missing.retrieval"
      />
      <template v-else>
        <template v-if="trail || retrievals.length > 0">
          <TurnSelections
            v-if="trail"
            :trail="trail"
            :texts-of="chunkTexts"
            :open-chunk="openChunk ?? null"
            @chain="showChain"
          />
          <ChunkRows
            v-for="(r, i) in trail ? [] : retrievals"
            :id="i === 0 ? 'context-list' : undefined"
            :key="r.id"
            :rows="r.chunks"
            :default-open="openChunk ?? null"
            :texts-of="() => chunkTexts(r)"
            :chainable="() => true"
            @chain="(row) => showChain(r, row.item.rank)"
          />
          <p
            v-if="retrievals.some((r) => r.truncated)"
            :class="[
              'mt-2 text-xs text-muted-foreground',
              trail ? 'px-3.5' : '',
            ]"
            data-testid="chunks-truncated"
          >
            Only the first {{ truncatedNoun }} of a long result are shown.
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
        <template v-if="noSearch">
          <p
            v-if="!noRetrieval"
            class="flex flex-wrap items-center gap-x-2 gap-y-1 px-3.5 text-sm text-muted-foreground"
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
              <LedgerSeqLink
                v-for="id in lowRetrieval.evidence.evidenceIds"
                :key="id"
                :seq="id"
                :label="`Evidence #${id}`"
                testid="omission-ledger-link"
              />
            </template>
          </p>
          <p
            v-else
            class="flex flex-wrap items-center gap-2 border-y border-warning/40 bg-warning/5 px-3.5 py-2 text-sm"
            data-testid="no-retrieval"
          >
            <component
              :is="ISSUES['missing-retrieval'].icon"
              class="size-4 shrink-0 text-warning"
              aria-hidden="true"
            />
            <span>The agent answered without retrieving context.</span>
            <LedgerSeqLink
              v-for="id in highEvidenceIds"
              :key="id"
              :seq="id"
              :label="`Evidence #${id}`"
              testid="omission-ledger-link"
            />
          </p>
        </template>
      </template>
    </section>

    <section aria-labelledby="turn-tools" data-testid="turn-tools">
      <h2 id="turn-tools" class="mb-2 px-3.5 text-sm font-medium">Tools</h2>
      <PlainUnavailable
        v-if="missing.tools.length > 0"
        class="mx-3.5"
        text="Tool calls are not measured here. It needs the tool spans of the agent."
        label="tool calls"
        testid="unavailable-tools"
        :missing="missing.tools"
      />
      <CallRows
        v-else-if="tools.length > 0"
        :rows="tools"
        :default-open="openCall ?? null"
        :texts="callRowTexts()"
      />
      <PlainUnavailable v-else class="mx-3.5" testid="turn-tools-none">
        No tool spans in this turn.
        <br />
        If the agent called a tool, its library did not send a span for it.
        <a
          :href="DOCS.agentTurnsTools"
          target="_blank"
          rel="noopener noreferrer"
          class="text-primary underline underline-offset-2"
          data-testid="turn-tools-none-docs"
          >How to instrument tools →</a
        >
      </PlainUnavailable>
    </section>

    <section
      v-if="
        hasActivity(turn.outsideTool) || turn.outsideTool.transport.length > 0
      "
      aria-labelledby="turn-outside-tool"
      data-testid="turn-outside-tool"
    >
      <h2 id="turn-outside-tool" class="mb-2 px-3.5 text-sm font-medium">
        Outside a tool
      </h2>
      <div class="border-y border-border px-3.5 py-1">
        <CallActivityLines :activity="turn.outsideTool" />
      </div>
    </section>

    <details
      v-if="turn.protocolCalls.count > 0"
      class="border-y border-border px-3.5 py-2 text-sm"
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
      class="border-y border-border px-3.5 py-2 text-sm"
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
            <LedgerSeqLink
              :seq="m.llmCall.ledgerSeq"
              testid="llm-ledger-link"
              class="ml-3"
            />
          </li>
          <OperationLine v-for="op in m.operations" :key="op.id" :op="op" />
        </template>
      </ul>
    </details>

    <AnswerLine :turn="turn" />
  </div>
</template>
