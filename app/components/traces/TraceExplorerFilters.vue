<script setup lang="ts">
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

const filters = defineModel<{
  q: string;
  service: string;
  status: string;
  from: string;
  to: string;
}>({ required: true });
defineEmits<{ apply: []; reset: [] }>();
</script>
<template>
  <form
    class="grid min-w-0 gap-3 lg:grid-cols-5"
    data-testid="trace-filters"
    @submit.prevent="$emit('apply')"
  >
    <div class="min-w-0 space-y-1">
      <Label for="trace-q">Search</Label
      ><Input
        id="trace-q"
        v-model="filters.q"
        maxlength="200"
        placeholder="Span name, trace ID or span ID"
        data-testid="trace-filter-q"
      />
    </div>
    <div class="min-w-0 space-y-1">
      <Label for="trace-service">Service</Label
      ><Input
        id="trace-service"
        v-model="filters.service"
        maxlength="200"
        data-testid="trace-filter-service"
      />
    </div>
    <div class="min-w-0 space-y-1">
      <Label for="trace-status">Status</Label
      ><select
        id="trace-status"
        v-model="filters.status"
        class="h-9 w-full rounded-md border border-input bg-background px-3 text-sm focus-visible:ring-[3px] focus-visible:ring-ring/50"
        data-testid="trace-filter-status"
      >
        <option value="">Any</option>
        <option value="unset">Unset</option>
        <option value="ok">OK</option>
        <option value="error">Error</option>
      </select>
    </div>
    <div class="min-w-0 space-y-1">
      <Label for="trace-from">Received after</Label
      ><Input
        id="trace-from"
        v-model="filters.from"
        type="datetime-local"
        data-testid="trace-filter-from"
      />
    </div>
    <div class="min-w-0 space-y-1">
      <Label for="trace-to">Received before</Label
      ><Input
        id="trace-to"
        v-model="filters.to"
        type="datetime-local"
        data-testid="trace-filter-to"
      />
    </div>
    <div class="flex flex-wrap gap-2 lg:col-span-5">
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
