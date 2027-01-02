<script setup lang="ts">
/** Header of the alerts tables; empty entries are left out. */
import { TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { CARD_HEAD } from "@/lib/table-cards";

defineProps<{
  columns: ReadonlyArray<string>;
  /** Adds a last column of row actions, named for screen readers only. */
  actions?: boolean;
}>();
</script>

<template>
  <TableHeader :class="CARD_HEAD">
    <TableRow class="hover:bg-transparent">
      <TableHead
        v-for="(column, i) in columns.filter((c) => c !== '')"
        :key="column"
        :class="['text-xs text-muted-foreground', i === 0 && 'px-3.5']"
        >{{ column }}</TableHead
      >
      <TableHead v-if="actions"><span class="sr-only">Actions</span></TableHead>
    </TableRow>
  </TableHeader>
</template>
