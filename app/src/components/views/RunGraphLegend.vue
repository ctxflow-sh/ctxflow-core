<script setup lang="ts">
/** What the lines of the step graph mean, and the list of its data flows as buttons (the keyboard and text way into an edge). */
import { List } from "@lucide/vue";
import type { RunGraphEdge } from "#shared/pipelines";
import { Button } from "@/components/ui/button";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { itemsLabel } from "@/lib/run-graph";

defineProps<{ flows: RunGraphEdge[] }>();
defineEmits<{ press: [edgeId: string] }>();
</script>

<template>
  <div
    class="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground"
    data-testid="run-graph-legend"
  >
    <span class="flex items-center gap-1.5">
      <svg class="h-2 w-7" aria-hidden="true">
        <line
          x1="0"
          y1="4"
          x2="28"
          y2="4"
          class="stroke-primary/80"
          stroke-width="2"
        />
      </svg>
      data: an item one step outputs, the next takes
    </span>
    <span class="flex items-center gap-1.5">
      <svg class="h-2 w-7" aria-hidden="true">
        <line
          x1="0"
          y1="4"
          x2="28"
          y2="4"
          class="stroke-muted-foreground/60"
          stroke-width="2"
          stroke-dasharray="2 5"
          stroke-linecap="round"
        />
      </svg>
      order only: no data declared
    </span>
    <Popover v-if="flows.length > 0">
      <PopoverTrigger as-child>
        <Button variant="outline" size="xs" data-testid="run-graph-flows">
          <List aria-hidden="true" /> Data flows ({{ flows.length }})
        </Button>
      </PopoverTrigger>
      <PopoverContent align="end" class="max-h-80 w-96 overflow-auto p-1">
        <ul>
          <li v-for="f in flows" :key="f.id">
            <button
              type="button"
              class="flex w-full items-center justify-between gap-3 rounded-sm px-2 py-1.5 text-left text-xs outline-none hover:bg-accent focus-visible:bg-accent"
              data-testid="run-graph-flow"
              :data-edge-id="f.id"
              @click="$emit('press', f.id)"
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
  </div>
</template>
