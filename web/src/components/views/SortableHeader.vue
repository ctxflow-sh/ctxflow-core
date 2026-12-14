<script setup lang="ts">
import { computed } from "vue";
import { ArrowDown, ArrowUp, ArrowUpDown } from "@lucide/vue";
import {
  INDEXED_SORTS,
  LONG_WINDOW_SORT_HINT,
  type SortOption,
} from "#shared/trace-read";
const props = defineProps<{
  type: "trace" | "span";
  field: string;
  current: string;
  options: readonly SortOption[];
  /** The window is longer than the sorts that no index serves accept. */
  longWindow?: boolean;
}>();
const emit = defineEmits<{ sort: [value: string] }>();
const entries = computed(() =>
  props.options.filter((option) => option.field === props.field),
);
const active = computed(() =>
  entries.value.find((option) => option.value === props.current),
);
const nextDirection = computed(() => {
  if (!active.value) return entries.value[0]?.defaultDirection;
  return active.value.direction === "asc" ? "desc" : "asc";
});
const icon = computed(() => {
  if (!active.value) return ArrowUpDown;
  return active.value.direction === "asc" ? ArrowUp : ArrowDown;
});
const next = computed(() =>
  entries.value.find((option) => option.direction === nextDirection.value),
);
/** The sort of this column needs a short window and the window is long. */
const disabled = computed(
  () =>
    props.longWindow === true &&
    !entries.value.some((option) => INDEXED_SORTS.includes(option.value)),
);
const label = computed(() => {
  const text = active.value
    ? `${active.value.header} sorted ${active.value.direction}; activate to sort ${next.value?.direction}`
    : `Sort by ${entries.value[0]?.header}, ${next.value?.direction}`;
  return disabled.value ? `${text}. ${LONG_WINDOW_SORT_HINT}` : text;
});
</script>
<template>
  <button
    type="button"
    class="inline-flex min-w-0 items-center gap-1 rounded text-left enabled:hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
    :class="[
      active ? 'font-medium text-foreground' : '',
      disabled ? 'cursor-not-allowed text-muted-foreground/60' : '',
    ]"
    :disabled="disabled"
    :title="disabled ? LONG_WINDOW_SORT_HINT : undefined"
    :data-testid="`sort-header-${type}-${field}`"
    :aria-label="label"
    @click="next && emit('sort', next.value)"
  >
    <span>{{ entries[0]?.header }}</span>
    <component
      :is="icon"
      class="size-3 shrink-0"
      :class="disabled ? 'opacity-40' : ''"
      :data-testid="`sort-icon-${type}-${field}`"
      :data-direction="active?.direction ?? 'idle'"
      aria-hidden="true"
    />
  </button>
</template>
