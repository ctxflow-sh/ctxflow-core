<script setup lang="ts">
import { computed, ref, watch, onMounted } from "vue";
import { useRoute, useRouter, RouterLink } from "vue-router";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { ORPCError } from "@orpc/client";
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import {
  traceDetailQuerySchema,
  traceRefParamsSchema,
} from "#shared/trace-read";
import { turnLabel } from "#shared/display-name";
import QueryState from "@/components/app/QueryState.vue";
import { Badge } from "@/components/ui/badge";
import TraceTimeline from "@/components/traces/TraceTimeline.vue";
import TraceTree from "@/components/traces/TraceTree.vue";
import SpanMetadata from "@/components/traces/SpanMetadata.vue";
import ViewError from "@/components/views/ViewError.vue";
import { formatDateTime } from "@/lib/format";
import { orpc } from "@/lib/orpc";
const view = useEnvironmentView();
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
/** A trace ref that cannot name a trace is a 404 of the whole page. */
const invalidRef = !traceRefParamsSchema.safeParse({
  environmentId: view.environmentId,
  traceRef,
}).success;
/** The span ref of a URL hash (`#span-<ref>`), or undefined when it names none. */
function spanOfHash(hash: string): string | undefined {
  return traceDetailQuerySchema.safeParse({
    span: hash.startsWith("#span-") ? hash.slice(6) : undefined,
  }).data?.span;
}
/**
 * The span of the URL hash. The span is read once the page is mounted.
 */
const hashSpan = ref<string>();
/** A span the API must keep among the spans (the trace may have more than it returns). */
const wantedSpan = ref<string>();
const {
  data,
  error,
  isPending,
  refetch: refresh,
} = useQuery(
  computed(() => ({
    ...orpc.envActivity.traces.get.queryOptions({
      input: {
        environmentId: view.environmentId,
        traceRef,
        span: wantedSpan.value,
      },
    }),
    enabled: view.ready.value && !invalidRef,
  })),
);
const failure = computed<unknown>(() => {
  if (view.error.value) return view.error.value;
  // Only a malformed ref is a 404 of the whole page; an API error shows inline with Retry.
  return invalidRef
    ? new ORPCError("NOT_FOUND", { status: 404, message: "Trace not found" })
    : null;
});
watch(
  () => route.hash,
  (hash) => {
    hashSpan.value = spanOfHash(hash);
  },
);
onMounted(() => {
  hashSpan.value = spanOfHash(route.hash);
  // Ask again, once, when the span of the opening hash is not among the spans returned.
  if (
    hashSpan.value &&
    !data.value?.spans.some((s) => s.spanRef === hashSpan.value)
  )
    wantedSpan.value = hashSpan.value;
});
/** The pipeline runs of the steps of the trace, once each. */
const runs = computed(() => {
  const seen = new Map<string, string | null>();
  for (const s of data.value?.links.steps ?? [])
    if (!seen.has(s.runRef)) seen.set(s.runRef, s.runName);
  return [...seen].map(([runRef, runName]) => ({ runRef, runName }));
});
useTitle(
  () =>
    `${data.value?.summary.name ?? "Trace"} · Traces · ${view.environmentName.value} · ctxflow`,
);
const selected = computed(() => {
  const spans = data.value?.spans ?? [];
  return (
    spans.find((s) => s.spanRef === hashSpan.value) ??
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
  <QueryState
    :pending="
      view.pending.value || (view.ready.value && !invalidRef && isPending)
    "
    :error="failure"
    @retry="view.reload()"
  >
    <div class="mx-auto min-w-0 max-w-6xl space-y-4" data-testid="trace-detail">
      <RouterLink
        :to="{ path: view.pathOf('traces'), query: listQuery }"
        class="inline-block text-sm text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
        data-testid="back-to-traces"
        >← Back to traces</RouterLink
      ><ViewError v-if="error" what="the trace" @retry="refresh()" /><template
        v-else-if="data"
        ><section
          class="min-w-0 rounded-lg border border-l-2 border-l-primary/30 bg-card p-5"
          data-testid="trace-summary"
        >
          <Badge variant="soft">Observed trace</Badge>
          <h1 class="mt-3 break-all text-2xl font-semibold">
            {{ data.summary.name }}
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
            v-if="data.links.turns.length"
            class="mt-3 flex flex-wrap gap-x-3 gap-y-1 text-sm"
            data-testid="trace-turns"
          >
            <span class="text-muted-foreground">Turns</span>
            <RouterLink
              v-for="t in data.links.turns"
              :key="t.ref"
              :to="view.pathOf(`turns/${t.ref}`)"
              class="text-primary underline-offset-2 hover:underline"
              data-testid="trace-turn-link"
              >{{ turnLabel(t.seq) }}</RouterLink
            >
          </p>
          <p
            v-if="runs.length"
            class="mt-3 flex flex-wrap gap-x-3 gap-y-1 text-sm"
            data-testid="trace-runs"
          >
            <span class="text-muted-foreground">Pipeline runs</span>
            <RouterLink
              v-for="r in runs"
              :key="r.runRef"
              :to="view.pathOf(`pipelines/${r.runRef}`)"
              class="text-primary underline-offset-2 hover:underline"
              data-testid="trace-run-link"
              >{{ r.runName ?? "Pipeline run" }}</RouterLink
            >
          </p>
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
            :links="data.links"
            @select="select"
          /></div
      ></template>
    </div>
  </QueryState>
</template>
