<script setup lang="ts">
/** What the lines of the step graph mean, and the list of its data flows as buttons (the keyboard and text way into an edge). */
import { List } from "@lucide/vue";
import { ref } from "vue";
import GraphLegend from "@/components/views/GraphLegend.vue";
import { Button } from "@/components/ui/button";
import type { LegendItem } from "@/lib/graph-style";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { itemsLabel } from "@/lib/run-graph";
import type { AnalyticsRunGraphEdge as RunGraphEdge } from "@/generated/api/types.gen";

const LINES: LegendItem[] = [
  { label: "data: an item one step outputs, the next takes", line: "solid" },
  { label: "order only: no data declared", line: "dotted" },
];
defineProps<{ flows: RunGraphEdge[] }>();
const emit = defineEmits<{ press: [edgeId: string] }>();
const open = ref(false);
let chosen = false;
/** A flow was chosen: the list closes and the owner takes the focus to the edge. Closed any other way (Escape), the focus goes back to the button. */
function choose(id: string): void {
  chosen = true;
  open.value = false;
  emit("press", id);
}
function keepFocus(e: Event): void {
  if (!chosen) return;
  chosen = false;
  e.preventDefault();
}
</script>

<template>
  <GraphLegend :items="LINES" testid="run-graph-legend">
    <Popover v-if="flows.length > 0" v-model:open="open">
      <PopoverTrigger as-child>
        <Button variant="outline" size="xs" data-testid="run-graph-flows">
          <List aria-hidden="true" /> Data flows ({{ flows.length }})
        </Button>
      </PopoverTrigger>
      <PopoverContent
        align="end"
        class="max-h-80 w-96 overflow-auto p-1"
        @close-auto-focus="keepFocus"
      >
        <ul>
          <li v-for="f in flows" :key="f.id">
            <button
              type="button"
              class="flex w-full items-center justify-between gap-3 rounded-sm px-2 py-1.5 text-left text-xs outline-none hover:bg-accent focus-visible:bg-accent"
              data-testid="run-graph-flow"
              :data-edge-id="f.id"
              @click="choose(f.id)"
            >
              <span class="min-w-0 truncate">{{ f.from }} → {{ f.to }}</span>
              <span class="shrink-0 text-primary">{{
                itemsLabel(f.items)
              }}</span>
            </button>
          </li>
        </ul>
      </PopoverContent>
    </Popover>
  </GraphLegend>
</template>
