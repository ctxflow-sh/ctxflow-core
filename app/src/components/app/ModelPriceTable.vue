<script setup lang="ts">
/** The table of model prices: a table from `lg`, a card per price below. */
import {
  Table,
  TableBody,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { CARDS_LG } from "@/lib/table-cards";

const HEADS = ["Input", "Output", "Cache read", "Cache write"] as const;
</script>

<template>
  <!-- Between `lg` and `xl` the cells are narrower, or the eight columns do not fit beside the sidebar. -->
  <Table
    size="dense"
    :class="[
      CARDS_LG.table,
      'border-b lg:max-xl:[&_td]:px-1.5 lg:max-xl:[&_th]:px-1.5',
    ]"
  >
    <TableHeader class="max-lg:sr-only">
      <TableRow>
        <TableHead>Model</TableHead>
        <TableHead>Provider</TableHead>
        <TableHead>Valid from</TableHead>
        <TableHead v-for="head in HEADS" :key="head" class="text-right">{{
          head
        }}</TableHead>
        <TableHead><span class="sr-only">Actions</span></TableHead>
      </TableRow>
    </TableHeader>
    <TableBody :class="CARDS_LG.body">
      <slot />
    </TableBody>
  </Table>
</template>
