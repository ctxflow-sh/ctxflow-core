<script setup lang="ts">
/**
 * The From / To inputs of the conversations filter. A bound that is a full time (a link from
 * Usage) takes times (in the viewer's zone), never a day mixed with a time.
 */
import { zoneLabel } from "#shared/format-time";
import { fromLocalInput, toLocalInput } from "@/lib/range";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

defineProps<{ timed: boolean }>();
const from = defineModel<string>("from", { required: true });
const to = defineModel<string>("to", { required: true });
</script>

<template>
  <div class="flex flex-col gap-1.5">
    <Label for="f-from" class="text-xs text-muted-foreground">From</Label>
    <Input
      v-if="timed"
      id="f-from"
      :model-value="toLocalInput(from, 'from')"
      type="datetime-local"
      class="h-9"
      data-testid="filter-from"
      @update:model-value="(v) => (from = fromLocalInput(String(v)))"
    />
    <Input
      v-else
      id="f-from"
      v-model="from"
      type="date"
      class="h-9"
      data-testid="filter-from"
    />
  </div>
  <div class="flex flex-col gap-1.5">
    <Label for="f-to" class="text-xs text-muted-foreground">To</Label>
    <Input
      v-if="timed"
      id="f-to"
      :model-value="toLocalInput(to, 'to')"
      type="datetime-local"
      class="h-9"
      data-testid="filter-to"
      @update:model-value="(v) => (to = fromLocalInput(String(v)))"
    />
    <Input
      v-else
      id="f-to"
      v-model="to"
      type="date"
      class="h-9"
      data-testid="filter-to"
    />
    <p v-if="timed" class="text-xs text-muted-foreground">
      Times are in your time zone ({{ zoneLabel(new Date()) }}).
    </p>
  </div>
</template>
