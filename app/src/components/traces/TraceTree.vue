<script setup lang="ts">
import { computed } from "vue";
import type { TraceSpanSummary as SpanSummary } from "@/generated/api/types.gen";
const props = defineProps<{ spans: SpanSummary[]; selected: string }>();
const emit = defineEmits<{ select: [ref: string] }>();
const forest = computed(() => {
  const byId = new Map(props.spans.map((s) => [s.spanId, s]));
  const children = new Map<string, SpanSummary[]>();
  const roots: SpanSummary[] = [];
  const unattached: SpanSummary[] = [];
  for (const span of props.spans) {
    if (span.parentSpanId === null) {
      roots.push(span);
      continue;
    }
    const parent = byId.get(span.parentSpanId);
    if (!parent || parent.spanId === span.spanId) {
      unattached.push(span);
      continue;
    }
    const seen = new Set([span.spanId]);
    let ancestor: SpanSummary | undefined = parent;
    let cycle = false;
    while (ancestor) {
      if (seen.has(ancestor.spanId)) {
        cycle = true;
        break;
      }
      seen.add(ancestor.spanId);
      ancestor = ancestor.parentSpanId
        ? byId.get(ancestor.parentSpanId)
        : undefined;
    }
    if (cycle) {
      unattached.push(span);
      continue;
    }
    const list = children.get(parent.spanId) ?? [];
    list.push(span);
    children.set(parent.spanId, list);
  }
  const visited = new Set<string>();
  const flatten = (starts: SpanSummary[]) => {
    const result: { span: SpanSummary; depth: number }[] = [];
    const stack = starts.map((span) => ({ span, depth: 0 })).reverse();
    while (stack.length) {
      const item = stack.pop();
      if (!item || visited.has(item.span.spanId)) continue;
      visited.add(item.span.spanId);
      result.push(item);
      for (const child of [...(children.get(item.span.spanId) ?? [])].reverse())
        stack.push({ span: child, depth: item.depth + 1 });
    }
    return result;
  };
  const attached = flatten(roots);
  const detached = flatten(unattached);
  detached.push(...flatten(props.spans));
  return { attached, detached };
});
</script>
<template>
  <section class="min-w-0 border-b border-border p-3" data-testid="trace-tree">
    <h2 class="mb-3 font-semibold">Received spans</h2>
    <template
      v-for="group in [
        { label: '', items: forest.attached },
        { label: 'Unattached spans', items: forest.detached },
      ]"
      :key="group.label"
      ><h3
        v-if="group.label && group.items.length"
        class="mt-4 mb-2 text-xs font-medium text-muted-foreground uppercase"
      >
        {{ group.label }}
      </h3>
      <ul>
        <li
          v-for="item in group.items"
          :key="item.span.spanRef"
          class="min-w-0"
          :style="{ paddingLeft: `${Math.min(item.depth, 6) * 12}px` }"
        >
          <button
            type="button"
            class="flex w-full min-w-0 items-center gap-2 rounded-md border-l-2 px-3 py-2 text-left text-sm hover:bg-accent focus-visible:ring-[3px] focus-visible:ring-ring/50"
            :class="
              selected === item.span.spanRef
                ? 'border-primary bg-accent'
                : 'border-border'
            "
            :aria-current="selected === item.span.spanRef ? 'true' : undefined"
            :title="item.span.name"
            data-testid="trace-tree-node"
            @click="emit('select', item.span.spanRef)"
          >
            <span class="min-w-0 truncate">{{
              item.span.name || "—"
            }}</span><span
              v-if="item.span.status === 'error'"
              class="ml-auto shrink-0 text-destructive"
              >Error</span
            >
          </button>
        </li>
      </ul></template
    >
  </section>
</template>
