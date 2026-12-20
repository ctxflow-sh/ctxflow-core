<script setup lang="ts">
/** App-wide notice that data is being rebuilt after an upgrade. Shown to instance admins only; the parent decides who. */
import { computed } from "vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";

const props = defineProps<{ pending: number; capped: boolean }>();

const nf = new Intl.NumberFormat("en-US");
const count = computed(
  () => `${nf.format(props.pending)}${props.capped ? "+" : ""}`,
);
/** A chain is one environment of one project. */
const noun = computed(() =>
  props.pending === 1 && !props.capped ? "environment" : "environments",
);

const COPY = {
  title: "Data rebuild pending",
  body: "The data of {count} {noun} must be rebuilt after an upgrade. Views can show incomplete or older-format data until the rebuild finishes.",
};
</script>

<template>
  <Alert
    status="warning"
    class="flex min-h-8 flex-wrap items-center gap-x-3 gap-y-0 rounded-none border-x-0 border-t-0 px-4 py-1 text-[13px]"
    data-testid="rebuild-banner"
  >
    <div class="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2">
      <AlertTitle class="line-clamp-none min-h-0">{{ COPY.title }}</AlertTitle>
      <AlertDescription class="block text-[13px]">{{
        COPY.body.replace("{count}", count).replace("{noun}", noun)
      }}</AlertDescription>
    </div>
  </Alert>
</template>
