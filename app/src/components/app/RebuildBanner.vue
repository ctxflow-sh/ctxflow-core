<script setup lang="ts">
/** App-wide notice that data is being rebuilt after an upgrade. Shown to instance admins only; the parent decides who. */
import { computed } from "vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";

const props = defineProps<{ pending: number; capped: boolean }>();

const nf = new Intl.NumberFormat("en-US");
const count = computed(
  () => `${nf.format(props.pending)}${props.capped ? "+" : ""}`,
);

const COPY = {
  title: "Data is being rebuilt",
  body: "The data of {count} chains is being rebuilt after an upgrade. Views can show incomplete or older-format data until it finishes.",
};
</script>

<template>
  <Alert
    status="warning"
    class="flex flex-wrap items-center gap-x-3 rounded-none border-x-0 border-t-0 py-2.5"
    data-testid="rebuild-banner"
  >
    <div class="min-w-0 flex-1">
      <AlertTitle>{{ COPY.title }}</AlertTitle>
      <AlertDescription>{{
        COPY.body.replace("{count}", count)
      }}</AlertDescription>
    </div>
  </Alert>
</template>
