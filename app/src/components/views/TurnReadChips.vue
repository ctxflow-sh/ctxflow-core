<script setup lang="ts">
/**
 * What the turn read and called, as chips: an item (chunk or record) opens its lineage, a tool call or
 * one of its HTTP, database or MCP calls opens its span in the detail panel.
 */
import { computed } from "vue";
import type { PickedItem } from "@/composables/useTurnSelection";
import { callSpanRef, type CallRow } from "@/lib/turn-rows";
import { operationText, toolLabel } from "@/lib/operation-text";

const props = defineProps<{ calls: CallRow[] }>();
defineEmits<{ item: [item: PickedItem]; span: [spanRef: string] }>();

interface Chip {
  key: string;
  kind: "item" | "tool" | "call";
  label: string;
  item?: PickedItem;
  span?: string;
}
const chips = computed<Chip[]>(() =>
  props.calls.flatMap((r): Chip[] => {
    const call = callSpanRef(r);
    const items = r.chunks.flatMap((c): Chip[] =>
      call === null
        ? []
        : [
            {
              key: `${r.id}-${c.item.rank}`,
              kind: "item",
              label: [c.document, c.ordinal].filter((p) => p).join(" · "),
              item: { call, rank: c.item.rank },
            },
          ],
    );
    const first = r.spans[0];
    const tool: Chip[] =
      r.tool && first !== undefined
        ? [
            {
              key: `${r.id}-tool`,
              kind: "tool",
              label: [toolLabel(r.name), r.serverName]
                .filter((p) => p)
                .join(" · "),
              span: first.spanRef,
            },
          ]
        : [];
    const seen = new Set<number>();
    const ops = r.spans.flatMap((s) =>
      s.activity.operations.flatMap((op): Chip[] => {
        if (seen.has(op.id)) return [];
        seen.add(op.id);
        return [
          {
            key: `${r.id}-${op.id}`,
            kind: "call",
            label: operationText(op),
            span: op.span.spanRef,
          },
        ];
      }),
    );
    return [...items, ...tool, ...ops];
  }),
);
const KIND_LABEL = { item: "Item", tool: "Tool", call: "Call" } as const;
</script>

<template>
  <div
    v-if="chips.length > 0"
    class="flex max-h-24 shrink-0 flex-wrap items-center gap-1.5 overflow-auto border-b border-border px-3.5 py-2"
    role="group"
    aria-label="Read and called"
    data-testid="turn-chips"
  >
    <button
      v-for="c in chips"
      :key="c.key"
      type="button"
      class="inline-flex max-w-full items-center gap-1.5 rounded-full border border-border bg-card px-2.5 py-0.5 text-xs outline-none hover:border-primary hover:bg-accent focus-visible:ring-3 focus-visible:ring-ring/50"
      :data-testid="`chip-${c.kind}`"
      :title="`${KIND_LABEL[c.kind]}: ${c.label}`"
      @click="
        c.item !== undefined
          ? $emit('item', c.item)
          : $emit('span', c.span ?? '')
      "
    >
      <span class="shrink-0 text-muted-foreground">{{
        KIND_LABEL[c.kind]
      }}</span>
      <span class="truncate">{{ c.label }}</span>
    </button>
  </div>
</template>
