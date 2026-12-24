<script setup lang="ts">
/** The amount of a cost. A partial one is a minimum: `≥ $0.0124`, read as "At least". Nothing without an amount. */
import { computed } from "vue";
import type { AnalyticsCost } from "@/generated/api/types.gen";
import { formatAmount } from "@/lib/usd";

const props = defineProps<{
  cost: Pick<AnalyticsCost, "status" | "amount">;
}>();

const amount = computed(() =>
  props.cost.amount === null ? null : formatAmount(props.cost.amount),
);
</script>

<template>
  <span
    v-if="amount !== null"
    class="whitespace-nowrap"
    :title="cost.status === 'partial' ? `At least ${amount}` : undefined"
    ><template v-if="cost.status === 'partial'"
      ><span class="sr-only">At least </span
      ><span aria-hidden="true">≥ </span></template
    >{{ amount }}</span
  >
</template>
