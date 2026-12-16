<script setup lang="ts">
/**
 * A select with its visible label, for toolbars and filter sheets: the app's {@link Select} under a
 * text label (inline in a toolbar, above the field when `stacked`). An empty option value ("Any") is
 * allowed: the select itself cannot hold an empty string, so it is swapped for a placeholder value here.
 * `hint` adds an (i) next to the field for what a disabled option needs.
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
import InfoPopover from "@/components/views/InfoPopover.vue";

interface SelectFieldOption {
  value: string;
  label: string;
  disabled?: boolean;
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
  /** Explains the options that are disabled; shown as an (i) next to the field. */
  hint?: string;
  /** Classes of the trigger (its width). */
  triggerClass?: string;
}>();
const model = defineModel<string>({ required: true });

const id = useId();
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
          >{{ o.label }}</SelectItem
        >
      </SelectContent>
    </Select>
    <InfoPopover v-if="hint" :label="label" :text="hint" />
  </div>
</template>
