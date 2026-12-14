<script setup lang="ts">
/** A coloured state chip (icon + one word) for the states every data view repeats. */

import { computed } from "vue";
import {
  CircleCheck,
  CircleSlash,
  Hourglass,
  PlugZap,
  Trash2,
  TriangleAlert,
} from "@lucide/vue";
import type { Component } from "vue";

type ChipKind =
  | "ok"
  | "warning"
  | "partial"
  | "na"
  | "stopped"
  | "not-collected"
  | "never"
  | "deleted";

const SPEC: Record<ChipKind, { icon: Component; label: string; tone: string }> =
  {
    ok: { icon: CircleCheck, label: "ok", tone: "text-success" },
    warning: { icon: TriangleAlert, label: "behind", tone: "text-warning" },
    partial: { icon: TriangleAlert, label: "partial", tone: "text-warning" },
    na: { icon: PlugZap, label: "n/a", tone: "text-muted-foreground" },
    stopped: { icon: TriangleAlert, label: "stopped", tone: "text-warning" },
    "not-collected": {
      icon: CircleSlash,
      label: "not collected",
      tone: "text-muted-foreground",
    },
    never: {
      icon: Hourglass,
      label: "never seen",
      tone: "text-muted-foreground",
    },
    deleted: { icon: Trash2, label: "deleted", tone: "text-destructive" },
  };

const props = defineProps<{
  kind: ChipKind;
  /** Replaces the default word. */
  label?: string;
  /** Icon only; the word stays for screen readers. */
  iconOnly?: boolean;
  /** With `iconOnly`, show the word below `md` (a card has room for it). */
  wordBelowMd?: boolean;
}>();
const spec = computed(() => SPEC[props.kind]);
const text = computed(() => props.label ?? spec.value.label);
</script>

<template>
  <span
    :class="[
      'inline-flex items-center gap-1 font-mono text-xs whitespace-nowrap',
      spec.tone,
    ]"
    :data-kind="kind"
    :title="iconOnly ? text : undefined"
  >
    <component :is="spec.icon" class="size-3.5 shrink-0" aria-hidden="true" />
    <span :class="iconOnly ? (wordBelowMd ? 'md:sr-only' : 'sr-only') : ''">{{
      text
    }}</span>
  </span>
</template>
