<script setup lang="ts">
/**
 * The content of a node of any of the graphs: a status icon, the name, and under it a second muted
 * line. In a box that holds other nodes (a header) the second line sits after the name. The card
 * around it is the canvas's; its border and tint come from `graph-style`.
 */
import type { Component } from "vue";
import { TONE_TEXT, type StateTone } from "@/lib/state-tone";

defineProps<{
  icon: Component;
  tone: StateTone;
  label: string;
  /** The second line: a count and a time, a version word. */
  sub?: string | null;
  /** The second line is red: the node failed. */
  subFailed?: boolean;
  /** The name is quieter than its neighbours (an attempt that was retried). */
  muted?: boolean;
  /** The node is the header of a box that holds other nodes. */
  container?: boolean;
}>();
</script>

<template>
  <span class="contents">
    <slot />
    <span
      :class="[
        'flex min-w-0 items-center gap-1.5',
        container ? 'text-[13px]' : 'text-[14px]',
      ]"
    >
      <component
        :is="icon"
        :class="['size-3.5 shrink-0', TONE_TEXT[tone]]"
        aria-hidden="true"
      />
      <slot name="lead" />
      <span
        :class="[
          'min-w-0 truncate font-medium',
          muted ? 'text-muted-foreground' : '',
        ]"
        aria-hidden="true"
        >{{ label }}</span
      >
      <slot name="trail" />
      <span
        v-if="container && sub"
        class="shrink-0 text-[12px] text-muted-foreground"
        aria-hidden="true"
        >{{ sub }}</span
      >
    </span>
    <span
      v-if="!container && sub"
      :class="[
        'truncate text-[12px]',
        subFailed ? 'text-destructive' : 'text-muted-foreground',
      ]"
      aria-hidden="true"
      >{{ sub }}</span
    >
  </span>
</template>
