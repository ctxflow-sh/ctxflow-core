<script setup lang="ts">
/**
 * A select with its visible label, for toolbars and filter sheets: the app's {@link Select} under a
 * text label (inline in a toolbar, above the field when `stacked`). An empty option value ("Any") is
 * allowed: the select itself cannot hold an empty string, so it is swapped for a placeholder value here.
 * `hint` is helper text for what a disabled option needs: beside the field from `xl`, below it the
 * description and tooltip of the trigger.
 */
import { computed, useId } from "vue";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";

interface SelectFieldOption {
  value: string;
  label: string;
  disabled?: boolean;
  /** `data-testid` of the option. */
  testid?: string;
}

/** Stands for the empty option value inside the select. */
const EMPTY = "__empty__";

defineProps<{
  options: ReadonlyArray<SelectFieldOption>;
  label: string;
  /** `data-testid` of the trigger. */
  testid: string;
  /** Label above the field (a sheet) instead of inline before it (a toolbar). */
  stacked?: boolean;
  /** Explains the options that are disabled; shown as text next to the field. */
  hint?: string;
  /** `data-testid` of the hint. */
  hintTestid?: string;
  /** Classes of the trigger (its width). */
  triggerClass?: string;
}>();
const model = defineModel<string>({ required: true });

const id = useId();
const hintId = `${id}-hint`;
const inner = computed({
  get: () => (model.value === "" ? EMPTY : model.value),
  set: (v: string) => {
    model.value = v === EMPTY ? "" : v;
  },
});
</script>

<template>
  <div
    :class="
      stacked ? 'min-w-0 space-y-1' : 'flex shrink-0 items-center gap-1.5'
    "
  >
    <Label
      :for="id"
      :class="
        stacked
          ? 'text-sm'
          : 'text-xs font-normal whitespace-nowrap text-muted-foreground'
      "
      >{{ label }}</Label
    >
    <Select v-model="inner">
      <SelectTrigger
        :id="id"
        :size="stacked ? 'default' : 'sm'"
        :class="[stacked ? 'w-full' : 'text-[13px]', triggerClass]"
        :data-testid="testid"
        :title="hint"
        :aria-describedby="hint ? hintId : undefined"
        :data-value="model"
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent>
        <SelectItem
          v-for="o in options"
          :key="o.value"
          :value="o.value === '' ? EMPTY : o.value"
          :disabled="o.disabled"
          :data-testid="o.testid"
          >{{ o.label }}</SelectItem
        >
      </SelectContent>
    </Select>
    <span
      v-if="hint"
      :id="hintId"
      class="hidden text-xs whitespace-nowrap text-muted-foreground xl:inline"
      :data-testid="hintTestid"
      >{{ hint }}</span
    >
  </div>
</template>
