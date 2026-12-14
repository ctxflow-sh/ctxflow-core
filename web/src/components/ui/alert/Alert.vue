<script setup lang="ts">
import type { HTMLAttributes } from "vue";
import type { AlertStatus, AlertVariants } from ".";
import { cn } from "@/lib/utils";
import { alertStatusDot, alertVariants } from ".";

const props = defineProps<{
  class?: HTMLAttributes["class"];
  variant?: AlertVariants["variant"];
  /** Renders the kit's colored status dot before the content. */
  status?: AlertStatus;
}>();
</script>

<template>
  <div
    data-slot="alert"
    :class="cn(alertVariants({ variant }), props.class)"
    role="alert"
  >
    <span
      v-if="status"
      data-slot="alert-dot"
      aria-hidden="true"
      :class="cn('mt-1.5 size-2 rounded-full', alertStatusDot[status])"
    />
    <slot />
  </div>
</template>
