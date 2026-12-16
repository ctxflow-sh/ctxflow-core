<script setup lang="ts">
/**
 * Head row of a list of received telemetry: one sortable column per field (a button with `aria-sort`
 * on its cell) and optional plain columns after them (default slot). Below `lg`, where the rows are
 * cards, the head stays for screen readers only.
 */
import { computed } from "vue";
import { ArrowDown, ArrowUp, ArrowUpDown } from "@lucide/vue";
import { TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { CARDS_LG } from "@/lib/table-cards";
import {
  INDEXED_SORTS,
  LONG_WINDOW_SORT_HINT,
  type SortOption,
} from "#shared/trace-read";

const props = defineProps<{
  type: "trace" | "span";
  columns: ReadonlyArray<{ field: string; class: string }>;
  options: readonly SortOption[];
  /** The sort the list has now (an option value). */
  sort: string;
  /** The window is longer than the sorts that no index serves accept. */
  longWindow: boolean;
}>();
const ICONS = { asc: ArrowUp, desc: ArrowDown, idle: ArrowUpDown } as const;
const ARIA_SORT = {
  asc: "ascending",
  desc: "descending",
  idle: "none",
} as const;
const emit = defineEmits<{ sort: [value: string] }>();

/** The direction a sort option takes after `direction` (a sort that is not active starts at its default). */
const flip = (direction: "asc" | "desc"): "asc" | "desc" =>
  direction === "asc" ? "desc" : "asc";

/** What a column header shows and does: its sort state, the next sort it selects, its label. */
const heads = computed(() =>
  props.columns.map((column) => {
    const entries = props.options.filter((o) => o.field === column.field);
    const active = entries.find((o) => o.value === props.sort);
    const nextDirection = active
      ? flip(active.direction)
      : entries[0]?.defaultDirection;
    const next = entries.find((o) => o.direction === nextDirection);
    /** The sort of this column needs a short window and the window is long. */
    const disabled =
      props.longWindow && !entries.some((o) => INDEXED_SORTS.includes(o.value));
    const text = active
      ? `${active.header} sorted ${active.direction}; activate to sort ${next?.direction}`
      : `Sort by ${entries[0]?.header}, ${next?.direction}`;
    const direction = active?.direction;
    return {
      ...column,
      header: entries[0]?.header,
      active,
      next,
      disabled,
      label: disabled ? `${text}. ${LONG_WINDOW_SORT_HINT}` : text,
      icon: ICONS[direction ?? "idle"],
      ariaSort: ARIA_SORT[direction ?? "idle"],
    };
  }),
);
</script>

<template>
  <TableHeader :class="CARDS_LG.head">
    <TableRow>
      <TableHead
        v-for="c in heads"
        :key="c.field"
        role="columnheader"
        :class="c.class"
        :aria-sort="c.ariaSort"
      >
        <button
          type="button"
          class="inline-flex min-w-0 items-center gap-1 rounded text-left enabled:hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
          :class="[
            c.active ? 'font-medium text-foreground' : '',
            c.disabled ? 'cursor-not-allowed text-muted-foreground/60' : '',
          ]"
          :disabled="c.disabled"
          :title="c.disabled ? LONG_WINDOW_SORT_HINT : undefined"
          :data-testid="`sort-header-${type}-${c.field}`"
          :aria-label="c.label"
          @click="c.next && emit('sort', c.next.value)"
        >
          <span>{{ c.header }}</span>
          <component
            :is="c.icon"
            class="size-3 shrink-0"
            :class="c.disabled ? 'opacity-40' : ''"
            :data-testid="`sort-icon-${type}-${c.field}`"
            :data-direction="c.active?.direction ?? 'idle'"
            aria-hidden="true"
          />
        </button>
      </TableHead>
      <slot />
    </TableRow>
  </TableHeader>
</template>
