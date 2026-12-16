<script setup lang="ts">
/** A short labelled value of a trace or span row (received time, duration); the label shows in the card below `md`. */
import { TableCell } from "@/components/ui/table";
import { CARD_CELL, CARD_LABELLED } from "@/lib/table-cards";

defineProps<{
  label: string;
  /** Muted colour, for the time. */
  muted?: boolean;
}>();
</script>

<template>
  <TableCell
    :class="[CARD_CELL, CARD_LABELLED, muted && 'text-muted-foreground']"
    class="tabular-nums"
    :data-label="label"
    ><slot
  /></TableCell>
</template>
