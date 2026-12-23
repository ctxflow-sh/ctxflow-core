<script setup lang="ts">
/** The fields of a score filter. A draft of the filter in use: nothing changes until Apply or Clear. */
import { computed, ref, useId, watch } from "vue";
import SelectField from "@/components/views/SelectField.vue";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  SCORE_SOURCES,
  SOURCE_LABELS,
  type ScoreFilterValue,
} from "@/lib/scores";
import type { EvalsFieldBody } from "@/generated/api/types.gen";

const props = defineProps<{
  fields: EvalsFieldBody[];
  filter: ScoreFilterValue | null;
  /** The fields could not be read. */
  failed: boolean;
}>();
const emit = defineEmits<{
  apply: [filter: ScoreFilterValue | null];
  retry: [];
}>();

const uid = useId();
const EMPTY = { fieldId: "", source: "", min: "", max: "", like: "" };
const draft = ref({ ...EMPTY });
watch(
  () => JSON.stringify(props.filter),
  () => {
    const f = props.filter;
    draft.value = {
      fieldId: f?.fieldId ?? "",
      source: f?.source ?? "",
      min: f?.min?.toString() ?? "",
      max: f?.max?.toString() ?? "",
      like: f !== null && f.min === f.max ? (f.min?.toString() ?? "") : "",
    };
  },
  { immediate: true },
);

const type = computed(
  () => props.fields.find((f) => f.id === draft.value.fieldId)?.valueType,
);
const fieldOptions = computed(() => [
  { value: "", label: "Any" },
  ...props.fields.map((f) => ({
    value: f.id,
    label: f.archivedAt === null ? f.name : `${f.name} (removed)`,
  })),
]);
const sourceOptions = [
  { value: "", label: "Any" },
  ...SCORE_SOURCES.map((s) => ({ value: s, label: SOURCE_LABELS[s] })),
];
const likeOptions = [
  { value: "", label: "Any" },
  { value: "1", label: "Like" },
  { value: "0", label: "Dislike" },
];

/** A bound as typed: null when empty; undefined when it is not a number from 0 to 1. */
function bound(text: string | number): number | null | undefined {
  const t = String(text).trim();
  if (t === "") return null;
  const n = Number(t);
  return n >= 0 && n <= 1 ? n : undefined;
}
const invalid = computed(() => {
  if (type.value !== "number") return false;
  const min = bound(draft.value.min);
  const max = bound(draft.value.max);
  if (min === undefined || max === undefined) return true;
  return min !== null && max !== null && min > max;
});

function apply(): void {
  if (invalid.value) return;
  const d = draft.value;
  const like = d.like === "" ? null : Number(d.like);
  let range: { min: number | null; max: number | null } = {
    min: null,
    max: null,
  };
  if (type.value === "like") range = { min: like, max: like };
  if (type.value === "number")
    range = { min: bound(d.min) ?? null, max: bound(d.max) ?? null };
  emit(
    "apply",
    d.fieldId === ""
      ? null
      : {
          fieldId: d.fieldId,
          source: SCORE_SOURCES.find((s) => s === d.source) ?? null,
          ...range,
        },
  );
}
function clear(): void {
  draft.value = { ...EMPTY };
  emit("apply", null);
}
/** Enter in a number box applies; on a select or a button it keeps its own meaning. */
function onEnter(event: KeyboardEvent): void {
  if (event.target instanceof HTMLInputElement) apply();
}
</script>

<template>
  <div
    role="group"
    aria-label="Filter by score"
    class="flex flex-col gap-2.5"
    @keydown.enter="onEnter"
  >
    <SelectField
      v-model="draft.fieldId"
      :options="fieldOptions"
      label="Score field"
      stacked
      testid="score-filter-field"
    />
    <p v-if="failed" role="alert" class="text-xs text-destructive">
      Could not load the score fields.
      <button type="button" class="underline" @click="emit('retry')">
        Retry
      </button>
    </p>
    <template v-if="draft.fieldId !== ''">
      <SelectField
        v-model="draft.source"
        :options="sourceOptions"
        label="Given by"
        stacked
        testid="score-filter-source"
      />
      <SelectField
        v-if="type === 'like'"
        v-model="draft.like"
        :options="likeOptions"
        label="Value"
        stacked
        testid="score-filter-like"
      />
      <div v-else-if="type === 'number'" class="flex gap-2">
        <div class="min-w-0 flex-1 space-y-1">
          <Label :for="`${uid}-min`">From (0 to 1)</Label>
          <Input
            :id="`${uid}-min`"
            v-model="draft.min"
            inputmode="decimal"
            :aria-invalid="invalid"
            data-testid="score-filter-min"
          />
        </div>
        <div class="min-w-0 flex-1 space-y-1">
          <Label :for="`${uid}-max`">To (0 to 1)</Label>
          <Input
            :id="`${uid}-max`"
            v-model="draft.max"
            inputmode="decimal"
            :aria-invalid="invalid"
            data-testid="score-filter-max"
          />
        </div>
      </div>
      <p v-if="invalid" role="alert" class="text-xs text-destructive">
        Give numbers from 0 to 1, the first not above the second.
      </p>
    </template>
    <div class="flex gap-2">
      <Button
        type="button"
        size="sm"
        :disabled="invalid"
        data-testid="score-filter-apply"
        @click="apply"
        >Apply score</Button
      >
      <Button
        type="button"
        size="sm"
        variant="outline"
        data-testid="score-filter-clear"
        @click="clear"
        >Clear</Button
      >
    </div>
  </div>
</template>
