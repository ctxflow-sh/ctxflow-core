<script setup lang="ts">
/**
 * The amount of a cost. A partial one is a minimum: `≥ $0.0124`, read as "At least", or `> $0` when it is under
 * $0.0001. Nothing without an amount.
 */
import { computed } from "vue";
import type { AnalyticsCost } from "@/generated/api/types.gen";
import { formatAmount, minimumAmount } from "@/lib/usd";

const props = defineProps<{
  cost: Pick<AnalyticsCost, "status" | "amount">;
}>();

const shown = computed(() => {
  const { status, amount } = props.cost;
  if (amount === null) return null;
  return status === "partial"
    ? { minimum: minimumAmount(amount), value: null }
    : { minimum: null, value: formatAmount(amount) };
});
</script>

<template>
  <span
    v-if="shown !== null"
    class="whitespace-nowrap"
    :title="
      shown.minimum
        ? `${shown.minimum.words} ${shown.minimum.value}`
        : undefined
    "
    ><template v-if="shown.minimum"
      ><span class="sr-only">{{ shown.minimum.words }} </span
      ><span aria-hidden="true">{{ shown.minimum.sign }} </span
      >{{ shown.minimum.value }}</template
    ><template v-else>{{ shown.value }}</template></span
  >
</template>
