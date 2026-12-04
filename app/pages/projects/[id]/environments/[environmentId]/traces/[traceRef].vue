<script setup lang="ts">
import type { TraceDetail } from "#shared/trace-read";
import { traceRefParamsSchema } from "#shared/trace-read";
import { Badge } from "@/components/ui/badge";
import TraceTimeline from "@/components/traces/TraceTimeline.vue";
import TraceTree from "@/components/traces/TraceTree.vue";
import SpanMetadata from "@/components/traces/SpanMetadata.vue";
import ViewError from "@/components/views/ViewError.vue";
import { formatDateTime } from "@/lib/format";
const view = await useEnvironmentView();
const route = useRoute();
const listQuery = ref<Record<string, string>>({});
onMounted(() => {
  try {
    const saved = sessionStorage.getItem(`trace-list:${view.pathOf("traces")}`);
    if (saved) {
      const parsed: unknown = JSON.parse(saved);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed))
        listQuery.value = Object.fromEntries(
          Object.entries(parsed).filter(
            (entry): entry is [string, string] => typeof entry[1] === "string",
          ),
        );
    }
  } catch {
    /* Ignore unavailable or malformed browser storage. */
  }
});
const router = useRouter();
const traceRef = String(route.params.traceRef);
if (
  !traceRefParamsSchema.safeParse({
    environmentId: view.environmentId,
    traceRef,
  }).success
)
  throw createError({ statusCode: 404, statusMessage: "Trace not found" });
const { data, error, refresh } = await useFetch<TraceDetail>(
  `/api/environments/${encodeURIComponent(view.environmentId)}/traces/${encodeURIComponent(traceRef)}`,
);
useHead({
  title: () =>
    `${data.value?.summary.spanNames[0] ?? "Trace"} · Traces · ${view.environment.name} · ctxflow`,
});
const selected = computed(() => {
  const spans = data.value?.spans ?? [];
  const ref = route.hash.startsWith("#span-") ? route.hash.slice(6) : "";
  return (
    spans.find((s) => s.spanRef === ref) ??
    spans.find((s) => s.parentSpanId === null) ??
    spans[0] ??
    null
  );
});
function select(ref: string) {
  void router.replace({ hash: `#span-${ref}` });
}
</script>
<template>
  <div class="mx-auto min-w-0 max-w-6xl space-y-4" data-testid="trace-detail">
    <NuxtLink
      :to="{ path: view.pathOf('traces'), query: listQuery }"
      class="inline-block text-sm text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
      data-testid="back-to-traces"
      >← Back to traces</NuxtLink
    ><ViewError v-if="error" what="the trace" @retry="refresh()" /><template
      v-else-if="data"
      ><section
        class="min-w-0 rounded-lg border border-l-2 border-l-primary/30 bg-card p-5"
        data-testid="trace-summary"
      >
        <Badge variant="soft">Observed trace</Badge>
        <h1 class="mt-3 break-all text-2xl font-semibold">
          {{ data.summary.spanNames[0] ?? "Trace" }}
        </h1>
        <p class="mt-1 text-sm text-muted-foreground">
          This view shows received spans; it does not infer completeness.
        </p>
        <div class="mt-4 flex flex-wrap gap-x-6 gap-y-2 text-sm">
          <span>{{ data.summary.spanCount }} spans</span
          ><span>{{ data.summary.errorCount }} errors</span
          ><span
            >Observed duration:
            {{
              data.summary.durationMs === null
                ? "—"
                : `${data.summary.durationMs.toFixed(2)} ms`
            }}</span
          ><span
            >Last received:
            {{ formatDateTime(data.summary.lastReceivedAt) }}</span
          >
        </div>
        <p
          v-if="data.truncated"
          class="mt-3 text-sm text-warning"
          data-testid="trace-truncated"
        >
          This view is limited to 1,000 received spans.
        </p>
        <p
          v-if="data.missingParentCount"
          class="mt-2 text-sm text-warning"
          data-testid="trace-missing-parents"
        >
          {{ data.missingParentCount }} spans have missing parents.
        </p>
      </section>
      <TraceTimeline
        :spans="data.spans"
        :selected="selected?.spanRef ?? ''"
        @select="select" />
      <div class="grid min-w-0 gap-4 md:grid-cols-2">
        <TraceTree
          :spans="data.spans"
          :selected="selected?.spanRef ?? ''"
          @select="select"
        /><SpanMetadata
          v-if="selected"
          :span="selected"
          :spans="data.spans"
          @select="select"
        /></div
    ></template>
  </div>
</template>
