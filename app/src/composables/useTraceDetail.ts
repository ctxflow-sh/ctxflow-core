import { ORPCError } from "@orpc/client";
import { useQuery } from "@tanstack/vue-query";
import { computed, ref, watch, type MaybeRefOrGetter, toValue } from "vue";
import { traceRefParamsSchema } from "#shared/trace-read";
import type { useEnvironmentView } from "@/composables/useEnvironmentView";
import { getTraceOptions } from "@/generated/api/@tanstack/vue-query.gen";

/**
 * Reads one trace of the environment for the trace split. A span the URL names is asked for with the
 * trace, so the API keeps it among the spans even when the trace has more than it returns. A ref that
 * cannot name a trace is a 404 (`failure`) and reads nothing.
 */
export function useTraceDetail(
  view: ReturnType<typeof useEnvironmentView>,
  traceRef: MaybeRefOrGetter<string>,
  span: MaybeRefOrGetter<string | undefined>,
) {
  const invalidRef = computed(
    () =>
      !traceRefParamsSchema.safeParse({
        environmentId: view.environmentId,
        traceRef: toValue(traceRef),
      }).success,
  );
  /** A span the API must keep among the spans: the one of the URL when the trace opened (or moved to). */
  const wantedSpan = ref<string>();
  watch(
    () => toValue(traceRef),
    () => {
      wantedSpan.value = toValue(span);
    },
    { immediate: true },
  );
  const query = useQuery(
    computed(() => ({
      ...getTraceOptions({
        path: {
          environmentId: view.environmentId,
          traceRef: toValue(traceRef),
        },
        query: { span: wantedSpan.value },
      }),
      enabled: view.ready.value && !invalidRef.value,
    })),
  );
  // A span picked later that the spans in hand lack (a link to the same trace): ask again with it.
  watch(
    () => [toValue(span), query.data.value] as const,
    ([wanted, data]) => {
      if (wanted && data && !data.spans.some((s) => s.spanRef === wanted))
        wantedSpan.value = wanted;
    },
  );
  const failure = computed<unknown>(() =>
    invalidRef.value
      ? new ORPCError("NOT_FOUND", { status: 404, message: "Trace not found" })
      : null,
  );
  return { ...query, invalidRef, failure };
}
