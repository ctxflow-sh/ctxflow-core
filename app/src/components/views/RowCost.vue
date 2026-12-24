<script setup lang="ts">
/** The cost of a conversation in the list: its amount, or that there is none to give. */
import CostAmount from "@/components/views/CostAmount.vue";
import type { AnalyticsCost } from "@/generated/api/types.gen";

defineProps<{ cost: AnalyticsCost }>();
</script>

<template>
  <span class="whitespace-nowrap" data-testid="conversation-row-cost">
    <CostAmount v-if="cost.amount !== null" :cost="cost" />
    <span v-else class="text-muted-foreground">Not available</span>
  </span>
</template>
