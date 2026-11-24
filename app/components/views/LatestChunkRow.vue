<script setup lang="ts">
/** Mockup row of a retrieved chunk with the proposed "served -> now" line under its lineage mark. */
import {
  DECLARED_SOURCE_ID,
  DECLARED_SOURCE_VERSION,
} from "#shared/agent-read";
import LatestSource from "@/components/views/LatestSource.vue";
import LineageBadge from "@/components/views/LineageBadge.vue";
import { Badge } from "@/components/ui/badge";
import { formatScore } from "@/lib/format";
import type { ChunkWithLatest } from "@/design/stale-now";

defineProps<{ item: ChunkWithLatest }>();
</script>

<template>
  <li
    class="grid grid-cols-[1.5rem_minmax(0,1fr)_7rem] items-center gap-x-3 gap-y-1 px-3 py-2.5"
    data-testid="chunk-row"
    :data-ref="item.ref"
  >
    <span class="font-mono text-xs text-muted-foreground">{{ item.rank }}</span>
    <div class="min-w-0">
      <p class="truncate font-mono text-[13px]">{{ item.ref }}</p>
      <div
        class="mt-0.5 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground"
      >
        <template v-if="item.declaredC1?.[DECLARED_SOURCE_ID]">
          <span>{{ item.declaredC1[DECLARED_SOURCE_ID] }}</span>
          <Badge
            v-if="item.declaredC1[DECLARED_SOURCE_VERSION]"
            variant="outline"
            class="px-1.5 py-0 font-mono text-[10px]"
            >{{ item.declaredC1[DECLARED_SOURCE_VERSION] }}</Badge
          >
        </template>
        <span v-else>unknown source</span>
      </div>
    </div>
    <div class="flex items-center gap-2">
      <div
        class="h-1.5 flex-1 overflow-hidden rounded-full bg-muted"
        aria-hidden="true"
      >
        <div
          v-if="item.score !== null"
          class="h-full rounded-full bg-primary"
          :style="{ width: `${Math.round(item.score * 100)}%` }"
        />
      </div>
      <span class="w-9 text-right font-mono text-xs tabular-nums">{{
        formatScore(item.score)
      }}</span>
    </div>
    <div class="col-span-full mt-1 sm:pl-9" data-testid="lineage">
      <LineageBadge
        :state="item.lineage.sourceState"
        :reason="item.lineage.sourceReasonCode"
      />
      <p
        class="mt-1.5 max-w-3xl text-[13px] leading-snug text-muted-foreground"
      >
        {{ item.lineage.sourceReason }}
      </p>
      <LatestSource :item="item" />
    </div>
  </li>
</template>
