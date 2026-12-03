<script setup lang="ts">
import { ArrowDown, ArrowUp, ArrowUpDown } from "@lucide/vue";
import type { SortOption } from "#shared/trace-read";
const props = defineProps<{
  type: "trace" | "span";
  field: string;
  current: string;
  options: readonly SortOption[];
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
const label = computed(() =>
  active.value
    ? `${active.value.header} sorted ${active.value.direction}; activate to sort ${next.value?.direction}`
    : `Sort by ${entries.value[0]?.header}, ${next.value?.direction}`,
);
</script>
<template>
  <button
    type="button"
    class="inline-flex min-w-0 items-center gap-1 rounded text-left hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
    :class="active ? 'font-medium text-foreground' : ''"
    :data-testid="`sort-header-${type}-${field}`"
    :aria-label="label"
    :aria-pressed="Boolean(active)"
    @click="next && emit('sort', next.value)"
  >
    <span>{{ entries[0]?.header }}</span>
    <component
      :is="icon"
      class="size-3 shrink-0"
      :data-testid="`sort-icon-${type}-${field}`"
      :data-direction="active?.direction ?? 'idle'"
      aria-hidden="true"
    />
  </button>
</template>
