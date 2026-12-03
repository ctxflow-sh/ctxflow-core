<script setup lang="ts">
import { Copy } from "@lucide/vue";
import { useClipboard } from "@vueuse/core";
import type { SpanSummary } from "#shared/trace-read";
import { Badge } from "@/components/ui/badge";
import { formatDateTime } from "@/lib/format";
const props = defineProps<{
  rows: SpanSummary[];
  base: string;
  query: Record<string, string>;
}>();
const { copy } = useClipboard();
function remember() {
  sessionStorage.setItem(
    `trace-list:${props.base}`,
    JSON.stringify(props.query),
  );
}
</script>
<template>
  <div
    class="overflow-hidden rounded-lg border bg-card"
    data-testid="span-list"
  >
    <div
      class="hidden grid-cols-[minmax(0,2fr)_minmax(0,1fr)_9rem_6rem_5rem_5rem] gap-3 border-b px-4 py-2 text-xs text-muted-foreground md:grid"
    >
      <span>Span</span><span>Service</span><span>Received</span
      ><span>Duration</span><span>Status</span><span>Trace</span>
    </div>
    <ul class="divide-y">
      <li
        v-for="r in rows"
        :key="r.spanRef"
        class="grid min-w-0 gap-2 border-l-2 border-l-primary/30 px-4 py-3 text-sm transition-colors hover:bg-accent/30 md:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_9rem_6rem_5rem_5rem] md:items-center md:gap-3"
        data-testid="span-row"
        :data-span-ref="r.spanRef"
        :data-received-at="r.receivedAt"
      >
        <div class="min-w-0">
          <NuxtLink
            :to="{
              path: `${base}/${r.traceRef}`,
              hash: `#span-${r.spanRef}`,
            }"
            class="block truncate font-medium hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
            :title="r.name"
            data-testid="span-link"
            @click="remember"
            >{{ r.name || "—" }}</NuxtLink
          >
          <p
            class="truncate text-xs text-muted-foreground"
            :title="`${r.kind} · ${r.scopeName ?? '—'}`"
          >
            {{ r.kind }} · {{ r.scopeName ?? "—" }}
          </p>
        </div>
        <span class="min-w-0 truncate" :title="r.serviceName ?? ''">{{
          r.serviceName ?? "—"
        }}</span><span class="text-muted-foreground">{{
          formatDateTime(r.receivedAt)
        }}</span
        ><span>{{
          r.durationMs === null ? "—" : `${r.durationMs.toFixed(2)} ms`
        }}</span
        ><span
          ><Badge :variant="r.status === 'error' ? 'destructive' : 'soft'">{{
            r.status
          }}</Badge></span
        ><span class="flex gap-3"
          ><button
            type="button"
            class="rounded text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
            :aria-label="`Copy trace ID ${r.traceId}`"
            :title="r.traceId"
            data-testid="copy-trace-id"
            @click="copy(r.traceId)"
          >
            <Copy class="size-4" /></button
          ><button
            type="button"
            class="rounded text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
            :aria-label="`Copy span ID ${r.spanId}`"
            :title="r.spanId"
            data-testid="copy-span-id"
            @click="copy(r.spanId)"
          >
            <Copy class="size-4" /></button
        ></span>
      </li>
    </ul>
  </div>
</template>
