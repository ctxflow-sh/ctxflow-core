<script setup lang="ts">
/**
 * Mockup of the retrieval chunks of a turn with a lineage mark per chunk: C6 state and reason, a
 * plain sentence, the C4 validity and an evidence panel. In T7 this merges into `ChunkList`.
 */
import { ChevronRight, PlugZap } from "@lucide/vue";
import LineageBadge from "@/components/views/LineageBadge.vue";
import { Badge } from "@/components/ui/badge";
import { formatScore } from "@/lib/format";
import {
  C4_LABEL,
  clock,
  describeLineage,
  shortHash,
  type ItemLineage,
  type LineageChunk,
} from "@/design/lineage";

defineProps<{ chunks: LineageChunk[] }>();

interface EvidenceRow {
  label: string;
  value: string | null;
  /** Text shown when there is no value. */
  empty: string;
}

/** Rows of the evidence panel of one verdict. */
function evidenceRows(l: ItemLineage): EvidenceRow[] {
  const { c6, c4 } = l;
  const pub = c6.published;
  let published: string | null = null;
  if (pub) {
    if (pub.deleted) published = "deleted";
    else if (pub.version)
      published = `${pub.version} · hash ${shortHash(pub.hash)}`;
    else published = "version not visible at level N1";
  }
  return [
    { label: "Retrieved at (t)", value: `${clock(l.t)} UTC`, empty: "" },
    {
      label: "Served by the agent",
      value: `${c6.servedVersion ?? "version not declared"} · hash ${shortHash(c6.servedHash)}`,
      empty: "",
    },
    {
      label: "Published at t",
      value: published,
      empty: "no source observation",
    },
    {
      label: "Observed",
      value: pub ? `${clock(pub.observedAt)} UTC · ${pub.level}` : null,
      empty: "-",
    },
    {
      label: "Poll window",
      value: pub?.since
        ? `${clock(pub.since)} to ${clock(pub.observedAt)} (every ${pub.pollIntervalS} s)`
        : null,
      empty: "-",
    },
    {
      label: "Index (C4)",
      value: [c4.validity, c4.reason, c4.index].filter(Boolean).join(" · "),
      empty: "",
    },
    {
      label: "Confidence",
      value: [c6.confidence ?? "none", c6.method].filter(Boolean).join(" · "),
      empty: "",
    },
    { label: "Events", value: c6.evidenceIds.join(", "), empty: "-" },
  ];
}
</script>

<template>
  <ol
    class="flex flex-col divide-y divide-border rounded-lg border border-border"
    data-testid="lineage-chunks"
  >
    <li
      v-for="c in chunks"
      :key="c.ref"
      class="px-3 py-2.5"
      data-testid="chunk-row"
      :data-ref="c.ref"
    >
      <div
        class="grid grid-cols-[1.5rem_minmax(0,1fr)_auto] items-center gap-x-3"
      >
        <span class="font-mono text-xs text-muted-foreground">{{
          c.rank
        }}</span>
        <div class="min-w-0">
          <p class="truncate font-mono text-[13px]">{{ c.ref }}</p>
          <div
            class="mt-0.5 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground"
          >
            <template v-if="c.sourceId">
              {{ c.sourceId }}
              <Badge
                v-if="c.lineage.c6.servedVersion"
                variant="outline"
                class="px-1.5 py-0 font-mono text-[10px]"
                >served {{ c.lineage.c6.servedVersion }}</Badge
              >
            </template>
            <span v-else>unknown source</span>
          </div>
        </div>
        <span class="font-mono text-xs tabular-nums text-muted-foreground">{{
          formatScore(c.score)
        }}</span>
      </div>

      <div class="mt-2 pl-9" data-testid="lineage">
        <div class="flex flex-wrap items-center gap-2">
          <LineageBadge
            :state="c.lineage.c6.state"
            :reason="c.lineage.c6.reason"
          />
          <Badge
            variant="outline"
            :class="[
              'px-1.5 py-0 text-[11px] font-normal',
              c.lineage.c4.validity === 'valid'
                ? 'text-muted-foreground'
                : c.lineage.c4.validity === 'not_valid'
                  ? 'border-destructive/50 text-destructive'
                  : 'border-dashed text-muted-foreground',
            ]"
            title="C4: was this chunk in the index at the retrieval time? Separate from the source state."
            data-testid="lineage-c4"
            >{{ C4_LABEL[c.lineage.c4.validity] }} ·
            {{ c.lineage.c4.reason }}</Badge
          >
        </div>
        <p
          class="mt-1.5 max-w-3xl text-[13px] leading-snug"
          :class="
            c.lineage.c6.state === 'unknown' ||
            c.lineage.c6.state === 'ambiguous'
              ? 'text-muted-foreground'
              : 'text-foreground'
          "
          data-testid="lineage-sentence"
        >
          {{ describeLineage(c.lineage) }}
        </p>
        <p
          v-if="c.lineage.c6.unlockedBy"
          class="mt-1 flex items-center gap-1.5 text-xs text-muted-foreground"
          data-testid="lineage-unlocked-by"
        >
          <PlugZap class="size-3.5 text-warning" aria-hidden="true" />
          Needs
          <span class="text-foreground">{{ c.lineage.c6.unlockedBy }}</span>
        </p>

        <details class="group mt-1.5" data-testid="lineage-evidence">
          <summary
            class="flex w-fit cursor-pointer list-none items-center gap-1 text-xs text-muted-foreground hover:text-foreground"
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
            <template v-for="row in evidenceRows(c.lineage)" :key="row.label">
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
