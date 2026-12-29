<script setup lang="ts">
/** One line of a difference with its numbers and its sign; empty where a column has no line. */
import type { DiffLine } from "@/lib/text-diff";

defineProps<{
  line: DiffLine | null;
  /** One number in a column of two, the old and the new one in a single column; null for none. */
  numbers: (number | null)[];
}>();

const SIGNS = { same: " ", removed: "-", added: "+" } as const;
const SPOKEN = { same: "", removed: "Removed: ", added: "Added: " } as const;
const ROW = { same: "", removed: "bg-destructive/10", added: "bg-success/15" };
const MARK = {
  same: "",
  removed: "bg-destructive/30",
  added: "bg-success/35",
};
</script>

<template>
  <div
    v-if="line === null"
    class="bg-muted/40"
    data-testid="prompt-diff-empty"
  />
  <div
    v-else
    class="flex min-w-0 px-3"
    :class="ROW[line.kind]"
    data-testid="prompt-diff-line"
    :data-kind="line.kind"
  >
    <span
      v-for="(number, i) in numbers"
      :key="i"
      class="w-10 shrink-0 text-muted-foreground tabular-nums select-none"
      aria-hidden="true"
      >{{ number }}</span
    >
    <span class="w-4 shrink-0 select-none" aria-hidden="true">{{
      SIGNS[line.kind]
    }}</span>
    <span class="min-w-0 flex-1 [overflow-wrap:anywhere] whitespace-pre-wrap"
      ><span class="sr-only">{{ SPOKEN[line.kind] }}</span
      ><template v-for="(part, i) in line.segments" :key="i"
        ><mark
          v-if="part.changed && line.kind !== 'same'"
          class="text-inherit"
          :class="MARK[line.kind]"
          >{{ part.text }}</mark
        ><template v-else>{{ part.text }}</template></template
      ></span
    >
  </div>
</template>
