<script setup lang="ts">
/** The differences of two texts, in one column or in two. The text is shown as text, never as markup. */
import { computed, nextTick, ref, watch } from "vue";
import DiffCell from "@/components/prompts/DiffCell.vue";
import { Button } from "@/components/ui/button";
import { foldRuns } from "@/lib/fold-runs";
import type { DiffLine } from "@/lib/text-diff";

const props = defineProps<{ lines: DiffLine[]; sideBySide: boolean }>();

/** What one column shows on a row; a null line is the gap of a column that has none there. */
interface Cell {
  line: DiffLine | null;
  numbers: (number | null)[];
}

/** Equal lines on the same row; the nth removed line of a change beside its nth added one. */
function paired(lines: DiffLine[]): Cell[][] {
  const rows: Cell[][] = [];
  let removed: DiffLine[] = [];
  let added: DiffLine[] = [];
  const row = (before: DiffLine | null, after: DiffLine | null): Cell[] => [
    { line: before, numbers: [before?.oldLine ?? null] },
    { line: after, numbers: [after?.newLine ?? null] },
  ];
  const flush = (): void => {
    for (let i = 0; i < Math.max(removed.length, added.length); i++)
      rows.push(row(removed[i] ?? null, added[i] ?? null));
    removed = [];
    added = [];
  };
  for (const line of lines) {
    if (line.kind === "removed") removed.push(line);
    else if (line.kind === "added") added.push(line);
    else {
      flush();
      rows.push(row(line, line));
    }
  }
  flush();
  return rows;
}

const rows = computed(() =>
  props.sideBySide
    ? paired(props.lines)
    : props.lines.map((line) => [
        { line, numbers: [line.oldLine, line.newLine] },
      ]),
);

/** Long unchanged runs are folded away, so a long text stays quick; a press shows one. */
const opened = ref(new Set<number>());
watch(
  () => [props.lines, props.sideBySide],
  () => opened.value.clear(),
);
const items = computed(() =>
  foldRuns(
    rows.value,
    (cells) => cells[0]?.line?.kind === "same",
    opened.value,
  ),
);

const list = ref<HTMLOListElement | null>(null);
/** Shows a folded run. Its button goes away, so the focus moves to the first row shown. */
async function unfold(at: number): Promise<void> {
  opened.value.add(at);
  await nextTick();
  const row = list.value?.querySelector(`[data-row="${at}"]`);
  if (row instanceof HTMLElement) row.focus();
}

/** Rows out of sight are not laid out. */
const ROW = "[contain-intrinsic-size:auto_1.4rem] [content-visibility:auto]";
</script>

<template>
  <div
    class="border-b border-border font-mono text-[13px] leading-relaxed"
    data-testid="prompt-diff"
  >
    <ol
      ref="list"
      :data-testid="sideBySide ? 'prompt-diff-split' : 'prompt-diff-inline'"
    >
      <li v-for="item in items" :key="item.at" :class="ROW">
        <Button
          v-if="'hidden' in item"
          variant="ghost"
          size="sm"
          class="w-full rounded-none font-sans text-muted-foreground"
          data-testid="prompt-diff-unfold"
          @click="unfold(item.at)"
          >Show {{ item.hidden }} unchanged lines</Button
        >
        <div
          v-else
          :class="[
            'outline-none focus-visible:ring-2 focus-visible:ring-ring/50 focus-visible:ring-inset',
            sideBySide && 'grid grid-cols-2 divide-x divide-border',
          ]"
          tabindex="-1"
          :data-row="item.at"
          data-testid="prompt-diff-row"
        >
          <DiffCell
            v-for="(cell, i) in item.row"
            :key="i"
            :line="cell.line"
            :numbers="cell.numbers"
          />
        </div>
      </li>
    </ol>
  </div>
</template>
