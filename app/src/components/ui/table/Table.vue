<script setup lang="ts">
import { provide, toRef } from "vue";
import type { HTMLAttributes } from "vue";
import { cn } from "@/lib/utils";
import { TABLE_SIZE_KEY, type TableSize } from "./context";

const props = withDefaults(
  defineProps<{
    class?: HTMLAttributes["class"];
    /** `dense` shrinks the head and the cells; the parts of the table follow it. */
    size?: TableSize;
  }>(),
  { size: "default" },
);
provide(TABLE_SIZE_KEY, toRef(props, "size"));
</script>

<template>
  <div data-slot="table-container" class="relative w-full overflow-auto">
    <table
      data-slot="table"
      :class="cn('w-full caption-bottom text-sm', props.class)"
    >
      <slot />
    </table>
  </div>
</template>
