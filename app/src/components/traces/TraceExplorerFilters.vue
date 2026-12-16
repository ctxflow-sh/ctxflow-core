<script setup lang="ts">
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import SelectField from "@/components/views/SelectField.vue";

const STATUS_OPTIONS = [
  { value: "", label: "Any" },
  { value: "unset", label: "Not set" },
  { value: "ok", label: "OK" },
  { value: "error", label: "Error" },
];

const filters = defineModel<{
  q: string;
  service: string;
  status: string;
}>({ required: true });
defineProps<{
  /** In the Filters sheet: the fields stack. Else one compact row of the toolbar. */
  inSheet?: boolean;
}>();
defineEmits<{ apply: []; reset: [] }>();
</script>
<template>
  <form
    :class="
      inSheet
        ? 'grid min-w-0 gap-3'
        : 'relative flex shrink-0 items-center gap-2 whitespace-nowrap'
    "
    data-testid="trace-filters"
    @submit.prevent="$emit('apply')"
  >
    <div :class="inSheet ? 'min-w-0 space-y-1' : 'shrink-0'">
      <Label for="trace-q" :class="!inSheet && 'sr-only'">Search</Label
      ><Input
        id="trace-q"
        v-model="filters.q"
        :size="inSheet ? 'default' : 'sm'"
        maxlength="200"
        :class="!inSheet && 'w-52 text-[13px]'"
        placeholder="Name, trace or span ID"
        data-testid="trace-filter-q"
      />
    </div>
    <div :class="inSheet ? 'min-w-0 space-y-1' : 'shrink-0'">
      <Label for="trace-service" :class="!inSheet && 'sr-only'">Service</Label
      ><Input
        id="trace-service"
        v-model="filters.service"
        :size="inSheet ? 'default' : 'sm'"
        maxlength="200"
        placeholder="Service"
        :class="!inSheet && 'w-32 text-[13px]'"
        data-testid="trace-filter-service"
      />
    </div>
    <SelectField
      v-model="filters.status"
      :options="STATUS_OPTIONS"
      label="Status"
      :stacked="inSheet"
      trigger-class="min-w-24"
      testid="trace-filter-status"
    />
    <div class="flex shrink-0 flex-wrap gap-2">
      <Button size="sm" type="submit" data-testid="trace-filters-apply"
        >Apply filters</Button
      ><Button
        size="sm"
        variant="outline"
        type="button"
        data-testid="trace-filters-reset"
        @click="$emit('reset')"
        >Reset filters</Button
      >
    </div>
  </form>
</template>
