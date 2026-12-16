<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import { inject, ref } from "vue";
import { cn } from "@/lib/utils";
import { TABLE_SIZE_KEY } from "./context";

const props = defineProps<{
  class?: HTMLAttributes["class"];
}>();
const size = inject(TABLE_SIZE_KEY, ref("default"));
</script>

<template>
  <th
    data-slot="table-head"
    :class="
      cn(
        size === 'dense' ? 'h-8 px-3 text-xs' : 'h-10 px-2',
        'text-foreground text-left align-middle font-medium whitespace-nowrap [&:has([role=checkbox])]:pr-0 *:[[role=checkbox]]:translate-y-0.5',
        props.class,
      )
    "
  >
    <slot />
  </th>
</template>
