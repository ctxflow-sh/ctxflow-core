<script setup lang="ts">
/** The differences of two texts, in one column or in two. The text is shown as text, never as markup. */
import { computed } from "vue";
import type { DiffLine } from "@/lib/text-diff";

const props = defineProps<{ lines: DiffLine[]; sideBySide: boolean }>();

const SIGNS = { same: " ", removed: "-", added: "+" } as const;
const SPOKEN = { same: "", removed: "Removed: ", added: "Added: " } as const;
const ROW = { same: "", removed: "bg-destructive/10", added: "bg-success/15" };
const MARK = {
  same: "",
  removed: "bg-destructive/30",
  added: "bg-success/35",
};

/** One column: every line, numbered in reading order. Two: the lines of each text in its own. */
const columns = computed(() => {
  if (!props.sideBySide)
    return [
      {
        id: "inline",
        rows: props.lines.map((line, i) => ({ line, number: i + 1 })),
      },
    ];
  return (["oldLine", "newLine"] as const).map((key) => ({
    id: key,
    rows: props.lines.flatMap((line) => {
      const number = line[key];
      return number === null ? [] : [{ line, number }];
    }),
  }));
});
</script>

<template>
  <div
    class="grid border-b border-border font-mono text-[13px] leading-relaxed"
    :class="sideBySide && 'grid-cols-2 divide-x divide-border'"
    data-testid="prompt-diff"
  >
    <ol
      v-for="column in columns"
      :key="column.id"
      class="min-w-0"
      :data-testid="`prompt-diff-${column.id}`"
    >
      <li
        v-for="{ line, number } in column.rows"
        :key="number + line.kind"
        class="grid grid-cols-[2.5rem_1rem_minmax(0,1fr)] px-3"
        :class="ROW[line.kind]"
        data-testid="prompt-diff-line"
        :data-kind="line.kind"
      >
        <span
          class="text-muted-foreground tabular-nums select-none"
          aria-hidden="true"
          >{{ number }}</span
        >
        <span class="select-none" aria-hidden="true">{{
          SIGNS[line.kind]
        }}</span>
        <span class="[overflow-wrap:anywhere] whitespace-pre-wrap"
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
      </li>
    </ol>
  </div>
</template>
