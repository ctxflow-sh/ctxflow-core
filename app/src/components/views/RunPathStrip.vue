<script setup lang="ts">
/**
 * The path of the picked item through the steps of the run, in order, each execution linking to its
 * span; where the path stops with no step that takes the item, a marker says so. It is the text
 * equivalent of the lit path on the graph.
 */
import { ArrowRight, OctagonMinus, RefreshCw, X } from "@lucide/vue";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import type { RunItemPath } from "#shared/pipelines";
import { Skeleton } from "@/components/ui/skeleton";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import type { PickedItem } from "@/composables/useRunPageState";
import { spanTo } from "@/lib/trace-links";

const props = defineProps<{
  picked: PickedItem;
  path: RunItemPath | undefined;
  pending: boolean;
  error: boolean;
}>();
defineEmits<{ clear: []; retry: [] }>();

const pathOf = useEnvPathOf();
/** Executions shown per step before "+N". */
const LINKS = 3;
const open = ref(new Set<string>());

const name = computed(
  () =>
    props.path?.items.find(
      (i) => i.ref === props.picked.ref && i.kind === props.picked.kind,
    )?.name ?? props.picked.ref,
);
/** Steps in the order of their first execution, with their executions. */
const steps = computed(() => {
  const by = new Map<string, RunItemPath["executions"]>();
  for (const e of props.path?.executions ?? []) {
    by.set(e.node, [...(by.get(e.node) ?? []), e]);
  }
  for (const n of props.path?.nodes ?? []) if (!by.has(n)) by.set(n, []);
  return [...by.entries()].map(([node, executions]) => ({ node, executions }));
});
const kindWord = (k: string): string => (k === "" ? "value" : k);
function toggle(node: string): void {
  const next = new Set(open.value);
  if (next.has(node)) next.delete(node);
  else next.add(node);
  open.value = next;
}
</script>

<template>
  <div
    class="rv-in pointer-events-auto flex max-w-full flex-wrap items-center gap-x-3 gap-y-1 rounded-md border border-border bg-card/95 px-3 py-1.5 text-xs shadow-sm backdrop-blur"
    data-testid="path-strip"
    :data-kind="picked.kind"
    :data-ref="picked.ref"
  >
    <span class="shrink-0 font-medium" data-testid="path-item">
      {{ name }}
      <span class="font-normal text-muted-foreground"
        >· {{ kindWord(picked.kind) }}</span
      >
    </span>
    <Skeleton v-if="pending" class="h-5 w-64" />
    <button
      v-else-if="error"
      type="button"
      class="inline-flex shrink-0 items-center gap-1 text-destructive underline-offset-2 hover:underline"
      data-testid="path-retry"
      @click="$emit('retry')"
    >
      <RefreshCw class="size-3" aria-hidden="true" /> Could not load the path.
      Try again
    </button>
    <template v-else-if="path">
      <ol class="flex flex-wrap items-center gap-1.5" data-testid="path-steps">
        <li
          v-for="(s, k) in steps"
          :key="s.node"
          class="flex items-center gap-1.5"
          data-testid="path-step"
          :data-node="s.node"
        >
          <ArrowRight
            v-if="k > 0"
            class="size-3 text-muted-foreground"
            aria-hidden="true"
          />
          <span class="rounded-md border border-border px-1.5 py-0.5">{{
            s.node
          }}</span>
          <template v-if="s.executions.length > 0">
            <RouterLink
              v-for="(e, n) in open.has(s.node)
                ? s.executions
                : s.executions.slice(0, LINKS)"
              :key="`${e.traceId}:${e.spanId}`"
              :to="spanTo(pathOf, e.span)"
              class="rounded-sm text-primary underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring/60"
              :aria-label="`Span of ${s.node}, execution ${n + 1}`"
              data-testid="path-span"
              >{{
                s.executions.length === 1 ? "span" : `#${n + 1}`
              }}</RouterLink
            >
            <button
              v-if="s.executions.length > LINKS"
              type="button"
              class="text-muted-foreground hover:text-foreground"
              :aria-expanded="open.has(s.node)"
              @click="toggle(s.node)"
            >
              {{
                open.has(s.node) ? "less" : `+${s.executions.length - LINKS}`
              }}
            </button>
          </template>
        </li>
      </ol>
      <span
        v-for="e in path.ends"
        :key="`${e.node}:${e.kind}`"
        class="inline-flex shrink-0 items-center gap-1 text-warning"
        data-testid="path-end"
        :data-node="e.node"
        :data-kind="e.kind"
      >
        <OctagonMinus class="size-3.5" aria-hidden="true" />
        Stops at {{ e.node }}: no step consumes this {{ kindWord(e.kind) }}
      </span>
      <span
        v-if="path.truncated"
        class="shrink-0 text-warning"
        data-testid="path-partial"
        >Partial path: the read was cut.</span
      >
    </template>
    <button
      type="button"
      class="ml-auto inline-flex shrink-0 items-center gap-1 rounded-md px-1.5 py-1 text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring/60"
      aria-label="Clear the selected item (Escape)"
      data-testid="path-clear"
      @click="$emit('clear')"
    >
      <X class="size-3.5" aria-hidden="true" /> Clear
    </button>
  </div>
</template>
