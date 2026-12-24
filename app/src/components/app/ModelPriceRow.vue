<script setup lang="ts">
/** One price of a model: a row of the table, a card on a narrow screen. */
import { computed } from "vue";
import { TableCell, TableRow } from "@/components/ui/table";
import { priceDay, providerLabel, type ShownPrice } from "@/lib/model-prices";
import { CARDS_LG } from "@/lib/table-cards";
import { formatPrice } from "@/lib/usd";

const props = defineProps<{ price: ShownPrice; testid: string }>();

/** A price with a later day does not price any call yet. */
const later = computed(
  () =>
    props.price.validFrom !== null &&
    Date.parse(props.price.validFrom) > Date.now(),
);
const from = computed(() =>
  props.price.validFrom === null ? "Always" : priceDay(props.price.validFrom),
);
const rates = computed(() => [
  { label: "Input", value: props.price.inputUsd },
  { label: "Output", value: props.price.outputUsd },
  { label: "Cache read", value: props.price.cacheReadUsd },
  { label: "Cache write", value: props.price.cacheWriteUsd },
]);
const cell = [CARDS_LG.cell, CARDS_LG.labelled];
</script>

<template>
  <TableRow
    :class="CARDS_LG.row"
    :data-model="price.model"
    :data-testid="testid"
  >
    <TableCell
      :class="CARDS_LG.cell"
      class="font-medium whitespace-normal max-lg:col-span-2"
    >
      <!-- The least width keeps a short name on one line when the columns are tight. -->
      <span class="inline-block min-w-32 break-all">{{ price.model }}</span>
      <span
        v-if="later"
        class="ml-1.5 inline-block rounded-sm border border-border px-1 text-xs font-normal whitespace-nowrap text-muted-foreground"
        >Not yet in use</span
      >
    </TableCell>
    <TableCell :class="cell" data-label="Provider">{{
      price.provider === null ? "Any" : providerLabel(price.provider)
    }}</TableCell>
    <TableCell :class="cell" data-label="Valid from" class="tabular-nums">{{
      from
    }}</TableCell>
    <TableCell
      v-for="rate in rates"
      :key="rate.label"
      :class="cell"
      :data-label="rate.label"
      class="text-right tabular-nums"
    >
      <template v-if="rate.value !== null">{{
        formatPrice(rate.value)
      }}</template>
      <span v-else class="text-muted-foreground">As input</span>
    </TableCell>
    <TableCell
      :class="CARDS_LG.cell"
      class="text-right max-lg:col-span-2 max-lg:pt-1"
    >
      <div class="flex justify-end gap-1.5 max-lg:justify-start">
        <slot />
      </div>
    </TableCell>
  </TableRow>
</template>
