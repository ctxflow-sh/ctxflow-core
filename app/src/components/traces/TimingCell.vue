<script setup lang="ts">
/** A short labelled value of a trace or span row (received time, duration); the label shows in the card below `lg`. */
import { TableCell } from "@/components/ui/table";
import { CARDS_LG } from "@/lib/table-cards";

defineProps<{
  label: string;
  /** Muted colour, for the time. */
  muted?: boolean;
}>();
</script>

<template>
  <TableCell
    :class="[
      CARDS_LG.cell,
      CARDS_LG.labelled,
      muted && 'text-muted-foreground',
    ]"
    class="tabular-nums"
    :data-label="label"
    ><slot
  /></TableCell>
</template>
