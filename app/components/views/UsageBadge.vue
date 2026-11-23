<script setup lang="ts">
/**
 * Usage verdict of one retrieved item. Wording is fixed: "used" or "no overlap detected",
 * never "ignored" (the precision of lexical-overlap-v1 against human judgment is unknown).
 */
import { Check, Minus } from "@lucide/vue";
import type { ItemUsage } from "#shared/agent-read";
import { Badge } from "@/components/ui/badge";
import { formatScore } from "@/lib/format";

defineProps<{
  /** Verdict of the item; null when the usage evaluator did not score it. */
  usage: ItemUsage | null;
  /** The assessment of the turn is incomplete: the verdict is muted and says so. */
  provisional?: boolean;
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
    :class="provisional ? 'opacity-60' : ''"
    data-testid="usage-used"
    :data-provisional="provisional ? 'true' : undefined"
    :title="`lexical-overlap-v1 overlap ${formatScore(usage.overlap)}${provisional ? ' (provisional: the assessment is incomplete)' : ''}`"
  >
    <Check /> used · {{ formatScore(usage.overlap) }}
  </Badge>
  <Badge
    v-else
    variant="outline"
    :class="['text-muted-foreground', provisional ? 'opacity-60' : '']"
    data-testid="usage-no-overlap"
    :data-provisional="provisional ? 'true' : undefined"
    :title="`lexical-overlap-v1 overlap ${formatScore(usage.overlap)}${provisional ? ' (provisional: the assessment is incomplete)' : ''}`"
  >
    <Minus /> no overlap detected · {{ formatScore(usage.overlap) }}
  </Badge>
</template>
