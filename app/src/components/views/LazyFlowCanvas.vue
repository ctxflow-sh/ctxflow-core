<script setup lang="ts" generic="N extends CanvasNode, E extends CanvasEdge">
/**
 * The entry to the graph canvas: it has the types of `FlowCanvas.vue` and loads it (and the graph
 * library) the first time a graph is on screen, so pages without a graph do not pay for it. Props,
 * events, the `node` slot and `focusNode` / `fit` are the canvas's own.
 */
import { defineAsyncComponent, ref } from "vue";
import type {
  CanvasEdge,
  CanvasNode,
  FlowCanvasEmits,
  FlowCanvasProps,
  FlowCanvasSlots,
} from "@/lib/graph-canvas";

const FlowCanvas = defineAsyncComponent(
  () => import("@/components/views/FlowCanvas.vue"),
);

const props = defineProps<FlowCanvasProps<N, E>>();
defineEmits<FlowCanvasEmits<N, E>>();
defineSlots<FlowCanvasSlots<N>>();

const inner = ref<{
  focusNode: (id: string) => Promise<void>;
  fit: () => void;
} | null>(null);
defineExpose({
  /** Moves the focus to the node `id` (nothing while the canvas is loading). */
  focusNode: async (id: string): Promise<void> => inner.value?.focusNode(id),
  fit: (): void => inner.value?.fit(),
});
</script>

<template>
  <FlowCanvas
    ref="inner"
    v-bind="props"
    @press="$emit('press', $event)"
    @press-edge="$emit('pressEdge', $event)"
  >
    <template #node="slot">
      <slot name="node" v-bind="slot" />
    </template>
  </FlowCanvas>
</template>
