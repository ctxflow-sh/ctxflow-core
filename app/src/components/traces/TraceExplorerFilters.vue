<script setup lang="ts">
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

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
        :size="inSheet ? 'default' : 'sm'"
        id="trace-q"
        v-model="filters.q"
        maxlength="200"
        :class="!inSheet && 'w-52 text-[13px]'"
        placeholder="Span name, trace ID or span ID"
        data-testid="trace-filter-q"
      />
    </div>
    <div :class="inSheet ? 'min-w-0 space-y-1' : 'shrink-0'">
      <Label for="trace-service" :class="!inSheet && 'sr-only'">Service</Label
      ><Input
        :size="inSheet ? 'default' : 'sm'"
        id="trace-service"
        v-model="filters.service"
        maxlength="200"
        placeholder="Service"
        :class="!inSheet && 'w-32 text-[13px]'"
        data-testid="trace-filter-service"
      />
    </div>
    <div :class="inSheet ? 'min-w-0 space-y-1' : 'shrink-0'">
      <Label for="trace-status" :class="!inSheet && 'sr-only'">Status</Label
      ><select
        id="trace-status"
        v-model="filters.status"
        class="rounded-md border border-input bg-background px-3 text-sm focus-visible:ring-[3px] focus-visible:ring-ring/50"
        :class="inSheet ? 'h-9 w-full' : 'h-8 text-[13px]'"
        data-testid="trace-filter-status"
      >
        <option value="">Any</option>
        <option value="unset">Unset</option>
        <option value="ok">OK</option>
        <option value="error">Error</option>
      </select>
    </div>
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
