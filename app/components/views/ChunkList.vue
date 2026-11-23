<script setup lang="ts">
/** Chunks of one retrieval: rank, score, provenance (source id and version) and usage. */
import { CircleHelp } from "@lucide/vue";
import {
  DECLARED_SOURCE_ID,
  DECLARED_SOURCE_VERSION,
  type ContextItemView,
  type ItemUsage,
} from "#shared/agent-read";
import UsageBadge from "@/components/views/UsageBadge.vue";
import { Badge } from "@/components/ui/badge";
import { formatScore } from "@/lib/format";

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
    </li>
  </ol>
</template>
