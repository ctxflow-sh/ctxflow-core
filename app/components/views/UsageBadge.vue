<script setup lang="ts">
/**
 * Usage verdict of one retrieved item. Wording is fixed: "used" or "no overlap detected",
 * never "ignored" (the precision of lexical-overlap-v1 against human judgment is unknown).
 */
import { Check, Minus } from "@lucide/vue";
import type { ItemUsage } from "@/components/views/types";
import { Badge } from "@/components/ui/badge";
import { formatScore } from "@/lib/format";

defineProps<{
  /** Verdict of the item; null when the usage evaluator did not score it. */
  usage: ItemUsage | null;
}>();
</script>

<template>
  <Badge
    v-if="usage === null"
    variant="outline"
    class="text-muted-foreground"
    data-testid="usage-not-scored"
    >not scored</Badge
  >
  <Badge
    v-else-if="usage.used"
    variant="soft"
    data-testid="usage-used"
    :title="`lexical-overlap-v1 overlap ${formatScore(usage.overlap)}`"
  >
    <Check /> used · {{ formatScore(usage.overlap) }}
  </Badge>
  <Badge
    v-else
    variant="outline"
    class="text-muted-foreground"
    data-testid="usage-no-overlap"
    :title="`lexical-overlap-v1 overlap ${formatScore(usage.overlap)}`"
  >
    <Minus /> no overlap detected · {{ formatScore(usage.overlap) }}
  </Badge>
</template>
