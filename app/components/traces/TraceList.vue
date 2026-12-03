<script setup lang="ts">
import { Copy } from "@lucide/vue";
import { useClipboard } from "@vueuse/core";
import type { TraceSummary } from "#shared/trace-read";
import { Badge } from "@/components/ui/badge";
import { formatDateTime } from "@/lib/format";
const props = defineProps<{
  rows: TraceSummary[];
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
    data-testid="trace-list"
  >
    <div
      class="hidden grid-cols-[minmax(0,2fr)_minmax(0,1.3fr)_9rem_7rem_4rem_4rem] gap-3 border-b px-4 py-2 text-xs text-muted-foreground md:grid"
    >
      <span>Trace</span><span>Services</span><span>Received</span
      ><span>Observed duration</span><span>Spans</span><span>Errors</span>
    </div>
    <ul class="divide-y">
      <li
        v-for="r in rows"
        :key="r.traceRef"
        class="grid min-w-0 gap-2 border-l-2 border-l-primary/30 px-4 py-3 text-sm transition-colors hover:bg-accent/30 md:grid-cols-[minmax(0,2fr)_minmax(0,1.3fr)_9rem_7rem_4rem_4rem] md:items-center md:gap-3"
        data-testid="trace-row"
        :data-trace-ref="r.traceRef"
        :data-received-at="r.lastReceivedAt"
      >
        <div class="min-w-0">
          <NuxtLink
            :to="{ path: `${base}/${r.traceRef}` }"
            class="block truncate font-medium hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
            :title="r.spanNames[0] ?? r.traceId"
            data-testid="trace-link"
            @click="remember"
            >{{ r.spanNames[0] ?? "—" }}</NuxtLink
          >
          <div class="mt-1 flex flex-wrap items-center gap-2">
            <Badge variant="soft">Observed</Badge
            ><Badge v-if="r.errorCount" variant="destructive">Error</Badge
            ><button
              type="button"
              class="rounded text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
              :aria-label="`Copy trace ID ${r.traceId}`"
              :title="r.traceId"
              data-testid="copy-trace-id"
              @click="copy(r.traceId)"
            >
              <Copy class="size-4" />
            </button>
          </div>
          <p
            v-if="r.spanNames[1]"
            class="truncate text-xs text-muted-foreground"
            :title="r.spanNames[1]"
          >
            {{ r.spanNames[1] }}
          </p>
        </div>
        <span
          class="min-w-0 truncate"
          :title="r.serviceNames.slice(0, 2).join(', ')"
          >{{ r.serviceNames.slice(0, 2).join(", ") || "—" }}</span><span
          class="text-muted-foreground"
          >{{ formatDateTime(r.lastReceivedAt) }}</span
        ><span>{{
          r.durationMs === null ? "—" : `${r.durationMs.toFixed(2)} ms`
        }}</span
        ><span>{{ r.spanCount }} <span class="md:hidden">spans</span></span
        ><span>{{ r.errorCount }} <span class="md:hidden">errors</span></span>
      </li>
    </ul>
  </div>
</template>
