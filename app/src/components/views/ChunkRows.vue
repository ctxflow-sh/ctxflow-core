<script setup lang="ts" generic="Row extends ChunkRow">
/**
 * One row per chunk delivered to the model: `# · document · chunk N · version · score · source mark`.
 * A record a tool read is a row of the same shape named `<source> · <id>`, with no chunk number
 * and no index row (a record has no index).
 * The reason sentence, the served → now line, the evidence ids and the chunk id live in the
 * expandable detail. An unknown source state is a quiet icon in the row; the detail says why.
 * A list of discarded rows is muted and marked with an icon: they were not delivered.
 */

import { watch, nextTick, useId } from "vue";
import { ArrowRight, ChevronRight, CircleMinus } from "@lucide/vue";
import { DECLARED_SOURCE_HASH, DECLARED_SOURCE_ID } from "#shared/agent-read";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import CopyId from "@/components/app/CopyId.vue";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import { TONE_TEXT } from "@/lib/state-tone";
import { isUnidentified, sourceMoved, type ChunkRow } from "@/lib/turn-view";
import TextBlock from "@/components/views/TextBlock.vue";
import { useToggleSet } from "@/composables/useToggleSet";
import { NOT_RECEIVED, type TextsOf } from "@/lib/turn-text";
import {
  formatDateTime,
  formatScore,
  hashLabel,
  versionLabel,
} from "@/lib/format";
import { declaredVersion } from "#shared/version-key";
import type { AnalyticsTextValue as TextValue } from "@/generated/api/types.gen";

const props = defineProps<{
  rows: Row[];
  /** Ref of a row open on load (deep link from an issue). */
  defaultOpen?: string | null;
  /** Texts by rank of the call of a row, shown in the detail; absent where text is not shown. */
  textsOf: (row: Row) => TextsOf<Map<number, TextValue>> | undefined;
  /** Whether the call of a row can be walked back: the row offers "Show chain". */
  chainable: (row: Row) => boolean;
  /** The rows of this list were left out by a step. */
  discarded?: boolean;
}>();
const emit = defineEmits<{ chain: [row: Row] }>();

/** An item with no id of its own and no text hash, or a resource (no artifact), is not in the chain (I2). */
function chainless(r: ChunkRow): boolean {
  return isUnidentified(r.item) || r.item.kind === "resource";
}

/** The texts of the call of a chunk row, as a list of none or one; a record shows no text. */
function chunkTextsOf(r: Row): TextsOf<Map<number, TextValue>>[] {
  const texts = r.kind === "chunk" ? props.textsOf(r) : undefined;
  return texts ? [texts] : [];
}

/** Text of a chunk: undefined while loading, null when it failed, else its value (or "not received"). */
function textOf(r: Row): TextValue | null | undefined {
  const values = props.textsOf(r)?.values;
  if (values === undefined || values === null) return values;
  return values.get(r.item.rank) ?? NOT_RECEIVED;
}

/** What tells a row apart: a chunk and a record can have the same ref. */
const keyOf = (r: Row): string => `${r.item.kind}:${r.item.ref}`;
/** The keys of the rows that a deep link names. */
const keysOf = (ref: string | null | undefined): string[] =>
  props.rows.filter((r) => r.item.ref === ref).map(keyOf);

const { open, toggle } = useToggleSet(keysOf(props.defaultOpen));

/** Unique per list: the same ref can appear in two retrievals of one turn. */
const uid = useId();
const detailId = (key: string): string => `chunk-detail-${uid}-${key}`;

watch(
  () => props.defaultOpen,
  async (ref) => {
    const keys = keysOf(ref);
    const [first] = keys;
    if (first === undefined) return;
    open.value = new Set([...open.value, ...keys]);

    await nextTick();
    document
      .getElementById(detailId(first))
      ?.scrollIntoView({ block: "nearest" });
  },
  { immediate: true },
);
</script>

<template>
  <ol
    :class="[
      'divide-y divide-border border-border',
      discarded ? 'border-b' : 'border-y',
    ]"
    data-testid="chunk-rows"
  >
    <li
      v-for="r in rows"
      :key="keyOf(r)"
      data-testid="chunk-row"
      :data-kind="r.kind"
      :data-ref="r.item.ref"
      :data-state="r.item.lineage.sourceState"
      :data-delivery="r.item.delivery.state"
    >
      <button
        type="button"
        class="grid w-full grid-cols-[1.25rem_minmax(0,1fr)_1rem] items-center gap-x-3 gap-y-1.5 px-3.5 py-2 text-left outline-none hover:bg-accent/30 focus-visible:bg-accent/40 sm:grid-cols-[1.25rem_minmax(0,1fr)_7.5rem_minmax(0,12.5rem)_1rem]"
        :aria-expanded="open.has(keyOf(r))"
        :aria-controls="detailId(keyOf(r))"
        data-testid="chunk-toggle"
        @click="toggle(keyOf(r))"
      >
        <span class="text-sm text-muted-foreground tabular-nums">{{
          r.item.rank
        }}</span>
        <span
          :class="[
            'min-w-0',
            discarded && r.item.delivery.state === 'delivered'
              ? 'break-words'
              : 'truncate',
            discarded ? 'text-muted-foreground' : '',
          ]"
          :title="r.item.declaredSource?.[DECLARED_SOURCE_ID] ?? undefined"
        >
          <template v-if="discarded && r.item.delivery.state === 'discarded'">
            <CircleMinus
              class="mr-1.5 inline size-3.5 align-[-2px]"
              aria-hidden="true"
              data-testid="chunk-not-delivered"
            /><span class="sr-only">Not delivered: </span>
          </template>
          <span data-testid="chunk-document">{{ r.document }}</span>
          <template v-if="r.ordinal">
            <span class="text-sm text-muted-foreground" aria-hidden="true">
              ·
            </span>
            <span
              class="text-sm text-muted-foreground"
              data-testid="chunk-ordinal"
              >{{ r.ordinal }}</span
            >
          </template>
          <span
            v-if="r.version"
            class="ml-1.5 text-sm text-muted-foreground"
            :title="r.versionRaw ?? undefined"
            data-testid="chunk-version"
            >{{ r.version }}</span
          >
          <span
            v-if="discarded && r.item.delivery.state === 'delivered'"
            class="ml-1.5 text-sm text-foreground"
            data-testid="chunk-still-delivered"
            >· still delivered, from another result</span
          >
        </span>
        <span
          class="col-start-2 row-start-2 flex flex-wrap items-center gap-x-4 gap-y-1 sm:contents"
        >
          <span
            class="flex w-28 items-center gap-2 sm:w-auto"
            data-testid="chunk-score"
            :title="`Retrieval score ${formatScore(r.item.score)}`"
          >
            <span
              class="h-1 flex-1 overflow-hidden rounded-full bg-muted"
              aria-hidden="true"
            >
              <span
                v-if="r.item.score !== null"
                class="block h-full rounded-full bg-foreground/55"
                :style="{ width: `${Math.round(r.item.score * 100)}%` }"
              />
            </span>
            <span class="w-8 text-right text-sm tabular-nums">{{
              formatScore(r.item.score)
            }}</span>
          </span>
          <span
            v-if="r.flag"
            :class="[
              'inline-flex min-w-0 items-center gap-1 text-sm',
              TONE_TEXT[r.flag.tone],
            ]"
            :title="r.flag.iconOnly ? r.flag.label : undefined"
            data-testid="chunk-flag"
            :data-tone="r.flag.tone"
          >
            <component
              :is="r.flag.icon"
              class="size-3.5 shrink-0"
              aria-hidden="true"
            /><span :class="r.flag.iconOnly ? 'sr-only' : 'truncate'">{{
              r.flag.label
            }}</span>
          </span>
          <span v-else class="hidden sm:block" />
        </span>
        <ChevronRight
          :class="[
            'col-start-3 row-start-1 size-4 text-muted-foreground transition-transform sm:col-start-auto sm:row-start-auto',
            open.has(keyOf(r)) ? 'rotate-90' : '',
          ]"
          aria-hidden="true"
        />
      </button>

      <div
        v-if="open.has(keyOf(r))"
        :id="detailId(keyOf(r))"
        class="flex flex-col gap-2 border-t border-dashed border-border bg-muted/30 px-3 py-3 text-sm sm:pr-4 sm:pl-12"
        data-testid="chunk-detail"
      >
        <TextBlock
          v-for="(texts, i) in chunkTextsOf(r)"
          :key="i"
          label="Chunk text"
          :value="textOf(r)"
          :store-text="texts.settings.storeText"
          :retention-days="texts.settings.retentionDays"
          testid="chunk-text"
        />
        <p
          :class="
            r.item.lineage.sourceState === 'stale'
              ? 'text-foreground'
              : 'text-muted-foreground'
          "
          data-testid="chunk-reason"
          :data-reason="r.item.lineage.sourceReasonCode"
        >
          <template v-if="r.item.lineage.sourceState === 'unknown'"
            >Source state not known.
          </template>
          <template
            v-if="
              r.kind === 'chunk' || r.item.lineage.sourceState !== 'unknown'
            "
            >{{ r.item.lineage.sourceReason }}.</template
          >
        </p>
        <p
          v-if="r.kind === 'chunk' && r.item.lineage.sourceUnlockedBy"
          class="text-muted-foreground"
          data-testid="chunk-unlocked-by"
        >
          Needs
          <DocLinkedText
            class="text-foreground"
            :text="r.item.lineage.sourceUnlockedBy"
            :code="r.item.lineage.sourceReasonCode"
          />
        </p>
        <p
          v-if="sourceMoved(r) && r.item.lineage.latest"
          class="flex flex-wrap items-center gap-x-1.5 gap-y-0.5"
          data-testid="chunk-served-now"
        >
          <span class="text-muted-foreground">Served</span>
          <span class="font-medium">{{ r.servedVersion }}</span>
          <code
            v-if="r.versionRaw !== null && r.versionRaw !== r.servedVersion"
            class="font-mono text-xs text-muted-foreground"
            >{{ r.versionRaw }}</code
          >
          <code class="font-mono text-xs text-muted-foreground">{{
            hashLabel(r.item.declaredSource?.[DECLARED_SOURCE_HASH])
          }}</code>
          <ArrowRight
            class="size-3.5 text-muted-foreground"
            aria-hidden="true"
          />
          <span class="text-muted-foreground">now</span>
          <template v-if="r.item.lineage.latest.deleted">
            <span class="font-medium text-warning">deleted</span>
          </template>
          <template v-else>
            <span class="font-medium text-warning">{{
              versionLabel(
                r.item.lineage.latest.version,
                r.item.lineage.latest.versionFacts,
                r.item.lineage.versionsLookedUp,
              )
            }}</span>
            <code
              v-if="
                declaredVersion(r.item.lineage.latest.version) !== null &&
                r.item.lineage.latest.version !==
                  versionLabel(
                    r.item.lineage.latest.version,
                    r.item.lineage.latest.versionFacts,
                    r.item.lineage.versionsLookedUp,
                  )
              "
              class="font-mono text-xs text-muted-foreground"
              >{{ r.item.lineage.latest.version }}</code
            >
            <code class="font-mono text-xs text-muted-foreground">{{
              hashLabel(r.item.lineage.latest.hash)
            }}</code>
          </template>
          <span class="text-muted-foreground"
            >· seen {{ formatDateTime(r.item.lineage.latest.observedAt) }}</span
          >
        </p>
        <p
          v-if="r.kind === 'chunk' && r.item.lineage.validity !== 'valid'"
          class="text-muted-foreground"
          data-testid="chunk-index-state"
        >
          Index: {{ r.item.lineage.validityReason }}.
        </p>
        <p
          v-if="r.kind === 'chunk' && r.item.lineage.validityUnlockedBy"
          class="text-muted-foreground"
          data-testid="chunk-index-unlocked-by"
        >
          Index needs
          <DocLinkedText
            class="text-foreground"
            :text="r.item.lineage.validityUnlockedBy"
            :code="r.item.lineage.validityReasonCode"
          />
        </p>
        <dl
          class="flex flex-wrap items-center gap-x-5 gap-y-1 text-xs text-muted-foreground"
        >
          <div
            v-for="[label, ids, testid] in [
              ['Evidence', r.item.lineage.evidenceIds, 'chunk-evidence'],
              [
                'Index events',
                r.item.lineage.indexEventIds,
                'chunk-index-events',
              ],
              [
                'Source events',
                r.item.lineage.sourceEventIds,
                'chunk-source-events',
              ],
            ] as const"
            v-show="ids.length > 0"
            :key="label"
            class="flex gap-1.5"
            :data-testid="testid"
          >
            <dt>{{ label }}</dt>
            <dd class="flex flex-wrap gap-x-2 font-mono">
              <LedgerSeqLink
                v-for="id in ids"
                :key="id"
                :seq="id"
                :label="`#${id}`"
                testid="chunk-ledger-link"
              />
            </dd>
          </div>
          <div class="flex min-w-0 items-center gap-1.5">
            <dt>{{ r.kind === "record" ? "Record" : "Chunk" }}</dt>
            <dd class="min-w-0 [&_code]:text-xs [&_code]:break-all">
              <CopyId
                :value="r.item.ref"
                :label="r.kind === 'record' ? 'record id' : 'chunk id'"
                testid="chunk-id"
              />
              <span v-if="r.ordinal" class="ml-2 text-muted-foreground"
                >{{ r.ordinal }} of this document, by order of appearance</span
              >
            </dd>
          </div>
        </dl>
        <p v-if="chainable(r)" class="text-xs" data-testid="chunk-chain">
          <span class="mr-1.5 text-muted-foreground">Chain</span>
          <span
            v-if="chainless(r)"
            class="text-muted-foreground"
            data-testid="chunk-chain-none"
            >{{
              r.item.kind === "resource"
                ? "Not in the chain: a resource has no artifact version."
                : "Not in the chain: the item has no id or text hash."
            }}</span
          >
          <button
            v-else
            type="button"
            class="rounded-sm text-sm text-primary underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
            data-testid="chunk-chain-open"
            @click="emit('chain', r)"
          >
            Show chain →
          </button>
        </p>
      </div>
    </li>
  </ol>
</template>
