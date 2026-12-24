<script setup lang="ts">
/** One price of a model: a row of the table, a card on a narrow screen. */
import { computed } from "vue";
import { Button } from "@/components/ui/button";
import { TableCell, TableRow } from "@/components/ui/table";
import type { ModelpricesModelPriceBody as Price } from "@/generated/api/types.gen";
import { priceDay, providerLabel } from "@/lib/model-prices";
import { CARDS_LG } from "@/lib/table-cards";
import { formatPrice } from "@/lib/usd";

const props = defineProps<{ price: Price; canConfigure: boolean }>();
defineEmits<{ edit: []; delete: [] }>();

const from = computed(() =>
  props.price.validFrom === null ? "Always" : priceDay(props.price.validFrom),
);
const rates = computed(() => [
  { label: "Input", value: props.price.inputUsd },
  { label: "Output", value: props.price.outputUsd },
  { label: "Cache read", value: props.price.cacheReadUsd },
  { label: "Cache write", value: props.price.cacheWriteUsd },
]);
/** Names the price for the buttons: a model can have several. */
const name = computed(() => {
  const { model, provider, validFrom } = props.price;
  const of = provider === null ? "" : `, ${providerLabel(provider)}`;
  const since = validFrom === null ? "" : `, from ${priceDay(validFrom)}`;
  return `${model}${of}${since}`;
});
const cell = [CARDS_LG.cell, CARDS_LG.labelled];
</script>

<template>
  <TableRow
    :class="CARDS_LG.row"
    :data-model="price.model"
    data-testid="model-price-row"
  >
    <TableCell
      :class="CARDS_LG.cell"
      class="font-medium break-all max-lg:col-span-2"
    >
      {{ price.model }}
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
      <div
        v-if="canConfigure"
        class="flex justify-end gap-1.5 max-lg:justify-start"
      >
        <Button
          variant="outline"
          size="sm"
          :aria-label="`Edit the price of ${name}`"
          data-testid="model-price-edit"
          @click="$emit('edit')"
          >Edit</Button
        >
        <Button
          variant="outline"
          size="sm"
          class="border-destructive/50 text-destructive"
          :aria-label="`Delete the price of ${name}`"
          data-testid="model-price-delete"
          @click="$emit('delete')"
          >Delete</Button
        >
      </div>
    </TableCell>
  </TableRow>
</template>
