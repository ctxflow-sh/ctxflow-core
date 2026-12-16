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
  <td
    data-slot="table-cell"
    :class="
      cn(
        size === 'dense' ? 'px-3 py-1.5 text-[13px]' : 'p-2',
        'align-middle whitespace-nowrap [&:has([role=checkbox])]:pr-0 *:[[role=checkbox]]:translate-y-0.5',
        props.class,
      )
    "
  >
    <slot />
  </td>
</template>
