<script setup lang="ts">
/**
 * Head row of a list of received telemetry: one sortable column per field (with `aria-sort`) and
 * optional plain columns after them (default slot). Hidden below `md`, where the rows are cards.
 */
import SortableHeader from "@/components/views/SortableHeader.vue";
import type { SortOption } from "#shared/trace-read";
import { TableHead, TableHeader, TableRow } from "@/components/ui/table";

const props = defineProps<{
  type: "trace" | "span";
  columns: ReadonlyArray<{ field: string; class: string }>;
  options: readonly SortOption[];
  /** The sort the list has now (an option value). */
  sort: string;
  /** The window is longer than the sorts that no index serves accept. */
  longWindow: boolean;
}>();
defineEmits<{ sort: [value: string] }>();
/** `aria-sort` of the column header of `field`: the direction when the list is sorted by it. */
const ariaSort = (field: string): "ascending" | "descending" | "none" => {
  const active = props.options.find(
    (o) => o.field === field && o.value === props.sort,
  );
  if (active === undefined) return "none";
  return active.direction === "asc" ? "ascending" : "descending";
};
</script>

<template>
  <TableHeader class="max-md:hidden">
    <TableRow>
      <TableHead
        v-for="c in columns"
        :key="c.field"
        role="columnheader"
        :class="c.class"
        :aria-sort="ariaSort(c.field)"
      >
        <SortableHeader
          :type="type"
          :field="c.field"
          :current="sort"
          :options="options"
          :long-window="longWindow"
          @sort="$emit('sort', $event)"
        />
      </TableHead>
      <slot />
    </TableRow>
  </TableHeader>
</template>
