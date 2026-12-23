<script setup lang="ts">
/**
 * The score filter of a list: a field, optionally a source and a range of values. In the toolbar it is a
 * button that opens its fields (not below `md`) and, while a filter is on, a removable chip: put it at the
 * start of the row, so the chip shows without scrolling. In the filters sheet (`inSheet`) the fields stand
 * open.
 */
import { useQuery } from "@tanstack/vue-query";
import { computed, nextTick, ref } from "vue";
import { ChevronDown } from "@lucide/vue";
import FilterChip from "@/components/views/FilterChip.vue";
import ScoreFilterFields from "@/components/scores/ScoreFilterFields.vue";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { SOURCE_LABELS, type ScoreFilterValue } from "@/lib/scores";
import { listScoreConfigsOptions } from "@/generated/api/@tanstack/vue-query.gen";

const props = defineProps<{
  projectId: string;
  /** Render the stacked form of a filters sheet instead of the button. */
  inSheet?: boolean;
}>();
const filter = defineModel<ScoreFilterValue | null>({ required: true });

// Archived fields too: their past scores are still there to find.
const fields = useQuery(
  computed(() =>
    listScoreConfigsOptions({
      path: { projectId: props.projectId },
      query: { includeArchived: true },
    }),
  ),
);

const open = ref(false);
// The lists filter turns: a field of conversations matches none.
const list = computed(() =>
  (fields.data.value ?? []).filter((f) => f.appliesTo === "answer"),
);
function apply(next: ScoreFilterValue | null): void {
  filter.value = next;
  open.value = false;
}

const chip = computed(() => {
  const f = filter.value;
  if (f === null) return null;
  const field = list.value.find((x) => x.id === f.fieldId);
  const parts = [field?.name ?? "score"];
  if (f.source !== null) parts.push(SOURCE_LABELS[f.source]);
  if (field?.valueType === "like" && f.min !== null && f.min === f.max)
    parts.push(f.min === 1 ? "Like" : "Dislike");
  else if (f.min !== null && f.max !== null) parts.push(`${f.min}–${f.max}`);
  else if (f.min !== null) parts.push(`≥ ${f.min}`);
  else if (f.max !== null) parts.push(`≤ ${f.max}`);
  return `Score: ${parts.join(" · ")}`;
});

const root = ref<HTMLElement | null>(null);
/** The chip goes with the filter: the focus moves to the first filter button of the toolbar on screen. */
async function removeChip(): Promise<void> {
  apply(null);
  await nextTick();
  const buttons = root.value
    ?.closest('[data-testid="toolbar"]')
    ?.querySelectorAll<HTMLElement>('button[aria-haspopup="dialog"]');
  Array.from(buttons ?? [])
    .find((b) => b.offsetParent !== null)
    ?.focus();
}

const BUTTON =
  "inline-flex h-7 shrink-0 items-center gap-1 rounded-md border border-border px-2 text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50";
</script>

<template>
  <div
    ref="root"
    :class="
      inSheet ? 'flex flex-col gap-2' : 'flex shrink-0 items-center gap-2'
    "
    data-testid="score-filter"
  >
    <template v-if="inSheet">
      <span class="text-xs text-muted-foreground">Score</span>
      <ScoreFilterFields
        :fields="list"
        :filter="filter"
        :failed="fields.isError.value"
        @apply="apply"
        @retry="fields.refetch()"
      />
    </template>
    <Popover v-else v-model:open="open">
      <PopoverTrigger as-child>
        <button
          type="button"
          :class="[BUTTON, 'max-md:hidden']"
          data-testid="score-filter-open"
        >
          Score<ChevronDown class="size-3.5" aria-hidden="true" />
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" class="w-64">
        <ScoreFilterFields
          :fields="list"
          :filter="filter"
          :failed="fields.isError.value"
          @apply="apply"
          @retry="fields.refetch()"
        />
      </PopoverContent>
    </Popover>
    <FilterChip
      v-if="chip !== null && !inSheet"
      :label="chip"
      testid="filter-chip-score"
      @remove="removeChip"
    />
  </div>
</template>
