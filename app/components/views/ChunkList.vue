<script setup lang="ts">
/**
 * Chunks of one retrieval: rank, score, provenance (source id and version), usage and lineage
 * (C6 source state and C4 index validity at the retrieval time, each with its reason and evidence).
 */
import { ChevronRight, CircleHelp, PlugZap } from "@lucide/vue";
import {
  DECLARED_SOURCE_HASH,
  DECLARED_SOURCE_ID,
  DECLARED_SOURCE_VERSION,
  type ContextItemView,
  type ItemUsage,
} from "#shared/agent-read";
import LatestSource from "@/components/views/LatestSource.vue";
import LineageBadge from "@/components/views/LineageBadge.vue";
import UsageBadge from "@/components/views/UsageBadge.vue";
import { Badge } from "@/components/ui/badge";
import { formatClock, formatScore, shortHash } from "@/lib/format";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import { C4_LABEL } from "@/lib/lineage";

const props = defineProps<{
  items: ContextItemView[];
  /** Usage verdicts by item ref; null when S7 is absent (usage column hidden). */
  usage: ItemUsage[] | null;
  /** The turn's assessment is incomplete: verdicts are shown muted. */
  provisional?: boolean;
}>();

/** Verdict of an item, null when not scored. */
function usageOf(ref: string): ItemUsage | null {
  return props.usage?.find((u) => u.ref === ref) ?? null;
}

interface EvidenceRow {
  label: string;
  value: string | null;
  /** Text shown when there is no value. */
  empty: string;
}

/** Rows of the evidence panel of one item. */
function evidenceRows(c: ContextItemView): EvidenceRow[] {
  const l = c.lineage;
  const pub = l.published;
  let published: string | null = null;
  if (l.sourceReasonCode === "source_deleted") published = "deleted";
  else if (pub.hash !== null)
    published = `${pub.version ?? "no version"} · hash ${shortHash(pub.hash)}`;
  else if (pub.level === "N1") published = "not visible at level N1";
  else if (pub.level !== null) published = "no hash published";
  const spanHash = c.declaredC1?.[DECLARED_SOURCE_HASH];
  const servedHash =
    spanHash === undefined && l.hashOrigin === "index-c1"
      ? "not declared (decided by index C1)"
      : `hash ${shortHash(spanHash)}`;
  const now = l.latest;
  let latest: string | null = null;
  if (now?.deleted === true)
    latest = `deleted · seen ${formatClock(now.observedAt)} UTC`;
  else if (now !== null && now.hash !== null)
    latest = `${now.version ?? "no version"} · hash ${shortHash(now.hash)}`;
  else if (now !== null)
    latest = `${now.version ?? "no version"} · ${now.level === "N1" ? "not visible at level N1" : "no hash published"}`;
  const ids = (label: string, list: number[]): EvidenceRow => ({
    label,
    value: list.length > 0 ? list.join(", ") : null,
    empty: "-",
  });
  return [
    {
      label: "Retrieved at (t)",
      value: l.t === null ? null : `${formatClock(l.t)} UTC`,
      empty: "no start time",
    },
    {
      label: "Served by the agent",
      value: `${c.declaredC1?.[DECLARED_SOURCE_VERSION] || "version not declared"} · ${servedHash}`,
      empty: "",
    },
    {
      label: "Published at t",
      value: published,
      empty: "no source observation",
    },
    {
      label: "Now",
      value: latest,
      empty: "no source observation",
    },
    {
      label: "Index (C4)",
      value: [l.validity, l.validityReasonCode, ...l.indexNames].join(" · "),
      empty: "",
    },
    {
      label: "Confidence",
      value: [l.confidence, l.hashOrigin].filter(Boolean).join(" · "),
      empty: "",
    },
    ids("Index events", l.indexEventIds),
    ids("Source events", l.sourceEventIds),
    ids("Events", l.evidenceIds),
  ];
}
</script>

<template>
  <ol
    class="flex flex-col divide-y divide-border rounded-lg border border-border"
  >
    <li
      v-for="c in items"
      :key="c.ref"
      class="grid grid-cols-[1.5rem_1fr] items-center gap-x-3 gap-y-1 px-3 py-2.5 sm:grid-cols-[1.5rem_minmax(0,1fr)_7rem_auto]"
      data-testid="chunk-row"
      :data-ref="c.ref"
    >
      <span class="font-mono text-xs text-muted-foreground">{{ c.rank }}</span>
      <div class="min-w-0">
        <p class="truncate font-mono text-[13px]" data-testid="chunk-ref">
          {{ c.ref }}
        </p>
        <div
          class="mt-0.5 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground"
        >
          <template v-if="c.declaredC1?.[DECLARED_SOURCE_ID]">
            <span data-testid="chunk-source">{{
              c.declaredC1[DECLARED_SOURCE_ID]
            }}</span>
            <Badge
              v-if="c.declaredC1[DECLARED_SOURCE_VERSION]"
              variant="outline"
              class="px-1.5 py-0 font-mono text-[10px]"
              data-testid="chunk-version"
              >{{ c.declaredC1[DECLARED_SOURCE_VERSION] }}</Badge
            >
          </template>
          <Badge
            v-else
            variant="outline"
            class="border-warning/50 px-1.5 py-0 text-[10px] text-warning"
            title="The retriever declared no source_id for this item"
            data-testid="chunk-unknown-source"
            ><CircleHelp /> unknown source</Badge
          >
          <span
            v-if="!c.hasContentHash"
            title="No content hash: cannot verify which text was served"
          >
            · no content hash
          </span>
        </div>
      </div>
      <div
        class="col-start-2 flex items-center gap-2 sm:col-start-auto"
        data-testid="chunk-score"
      >
        <div
          class="h-1.5 flex-1 overflow-hidden rounded-full bg-muted"
          aria-hidden="true"
        >
          <div
            v-if="c.score !== null"
            class="h-full rounded-full bg-primary"
            :style="{ width: `${Math.round(c.score * 100)}%` }"
          />
        </div>
        <span class="w-9 text-right font-mono text-xs tabular-nums">{{
          formatScore(c.score)
        }}</span>
      </div>
      <div
        v-if="usage !== null"
        class="col-start-2 sm:col-start-auto sm:justify-self-end"
      >
        <UsageBadge :usage="usageOf(c.ref)" :provisional="provisional" />
      </div>

      <div class="col-span-full mt-1 sm:pl-9" data-testid="lineage">
        <div class="flex flex-wrap items-center gap-2">
          <LineageBadge
            :state="c.lineage.sourceState"
            :reason="c.lineage.sourceReasonCode"
          />
          <Badge
            variant="outline"
            :class="[
              'px-1.5 py-0 text-[11px] font-normal',
              c.lineage.validity === 'valid'
                ? 'text-muted-foreground'
                : c.lineage.validity === 'not_valid'
                  ? 'border-destructive/50 text-destructive'
                  : 'border-dashed text-muted-foreground',
            ]"
            :title="`C4: was this chunk in the index at the retrieval time? Separate from the source state. Reason: ${c.lineage.validityReasonCode}`"
            data-testid="lineage-c4"
            :data-validity="c.lineage.validity"
            :data-reason="c.lineage.validityReasonCode"
            >{{ C4_LABEL[c.lineage.validityReasonCode] }}</Badge
          >
        </div>
        <p
          class="mt-1.5 max-w-3xl text-[13px] leading-snug"
          :class="
            c.lineage.sourceState === 'unknown' ||
            c.lineage.sourceState === 'ambiguous'
              ? 'text-muted-foreground'
              : 'text-foreground'
          "
          data-testid="lineage-sentence"
        >
          {{ c.lineage.sourceReason }}
        </p>
        <LatestSource :item="c" />
        <p
          v-if="c.lineage.sourceUnlockedBy"
          class="mt-1 flex items-start gap-1.5 text-xs text-muted-foreground"
          data-testid="lineage-unlocked-by"
        >
          <PlugZap
            class="mt-0.5 size-3.5 shrink-0 text-warning"
            aria-hidden="true"
          />
          <span
            >Needs
            <span class="text-foreground"
              ><DocLinkedText
                :text="c.lineage.sourceUnlockedBy"
                :code="c.lineage.sourceReasonCode" /></span
          ></span>
        </p>
        <p
          v-if="c.lineage.validityUnlockedBy"
          class="mt-1 flex items-start gap-1.5 text-xs text-muted-foreground"
          data-testid="lineage-c4-unlocked-by"
        >
          <PlugZap
            class="mt-0.5 size-3.5 shrink-0 text-warning"
            aria-hidden="true"
          />
          <span
            >Index needs
            <span class="text-foreground"
              ><DocLinkedText
                :text="c.lineage.validityUnlockedBy"
                :code="c.lineage.validityReasonCode" /></span
          ></span>
        </p>

        <details class="group mt-1.5" data-testid="lineage-evidence">
          <summary
            class="flex w-fit cursor-pointer list-none items-center gap-1 rounded-sm text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 [&::-webkit-details-marker]:hidden"
          >
            <ChevronRight
              class="size-3.5 transition-transform group-open:rotate-90"
              aria-hidden="true"
            />
            Evidence
          </summary>
          <dl
            class="mt-2 grid max-w-3xl grid-cols-[8.5rem_minmax(0,1fr)] gap-x-4 gap-y-1 rounded-md border border-border bg-muted/30 p-3 text-xs"
          >
            <template v-for="row in evidenceRows(c)" :key="row.label">
              <dt class="text-muted-foreground">{{ row.label }}</dt>
              <dd
                :class="
                  row.value === null ? 'text-muted-foreground' : 'font-mono'
                "
              >
                {{ row.value ?? row.empty }}
              </dd>
            </template>
          </dl>
        </details>
      </div>
    </li>
  </ol>
</template>
