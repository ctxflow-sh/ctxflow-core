<script setup lang="ts">
/**
 * A success notice with a check, a title and an optional second line or content. As a bar it is full width, with a close button
 * (it sits at the top of a page); as a block it has the radius of the card it sits in and no button; as a row it
 * takes the place of an entry of a list, which announces it itself. `action` is the slot of a button after the text.
 */
import { CircleCheck, X } from "@lucide/vue";

withDefaults(
  defineProps<{
    title: string;
    detail?: string;
    testid: string;
    variant?: "bar" | "block" | "row";
  }>(),
  { detail: undefined, variant: "bar" },
);

defineEmits<{ close: [] }>();
</script>

<template>
  <div
    :role="variant === 'row' ? undefined : 'status'"
    :data-testid="testid"
    class="flex items-start gap-3 border-success bg-success/15 px-4 py-2.5 text-sm text-foreground"
    :class="{
      'w-full border-b': variant === 'bar',
      'mb-6 rounded-lg border border-success/60': variant === 'block',
      'border-b': variant === 'row',
    }"
  >
    <CircleCheck
      class="mt-0.5 size-4 shrink-0 text-success"
      aria-hidden="true"
    />
    <div class="min-w-0 flex-1">
      <p class="font-semibold">{{ title }}</p>
      <p v-if="detail" class="text-[13px] text-muted-foreground">
        {{ detail }}
      </p>
      <slot />
    </div>
    <slot name="action" />
    <button
      v-if="variant === 'bar'"
      type="button"
      aria-label="Dismiss"
      class="-mr-1 mt-px shrink-0 rounded-sm p-0.5 text-muted-foreground hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
      data-testid="notice-dismiss"
      @click="$emit('close')"
    >
      <X class="size-4" aria-hidden="true" />
    </button>
  </div>
</template>
