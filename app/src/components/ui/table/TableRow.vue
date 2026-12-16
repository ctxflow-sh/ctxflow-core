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
  <tr
    data-slot="table-row"
    :class="
      cn(
        'hover:bg-muted/50 data-[state=selected]:bg-muted border-b transition-colors',
        size === 'dense' && 'hover:bg-accent/40',
        props.class,
      )
    "
  >
    <slot />
  </tr>
</template>
