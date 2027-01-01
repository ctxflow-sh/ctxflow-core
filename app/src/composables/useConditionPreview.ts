/**
 * The preview of a condition: its value now and its series over a range, read again a moment after the condition
 * stops changing. `condition` is null while it cannot be read (an incomplete form).
 */
import { keepPreviousData, useQuery } from "@tanstack/vue-query";
import { watchDebounced } from "@vueuse/core";
import { computed, ref, shallowRef, toValue, type MaybeRefOrGetter } from "vue";
import { previewAlertRule } from "@/generated/api/sdk.gen";
import type { AlertsPreviewRequestBody as PreviewRequest } from "@/generated/api/types.gen";
import {
  periodFor,
  periodsOf,
  type Period,
  type SeriesRange,
} from "@/lib/alerts";

const DEBOUNCE_MS = 400;

export type PreviewCondition = Omit<PreviewRequest, "range" | "period">;

/** The preview of `condition` with the range and the period chosen for its chart. */
export function useConditionPreview(
  projectId: string,
  condition: MaybeRefOrGetter<PreviewCondition | null>,
) {
  const range = ref<SeriesRange>("24h");
  const chosen = ref<Period | null>(null);
  const window = computed(() => toValue(condition)?.windowSeconds ?? 900);
  const period = computed(() =>
    periodFor(range.value, window.value, chosen.value),
  );
  const periods = computed(() => periodsOf(range.value));

  const body = computed((): PreviewRequest | null => {
    const value = toValue(condition);
    return value === null
      ? null
      : { ...value, range: range.value, period: period.value };
  });
  // A string, so that an equal body built again does not restart the wait.
  const key = computed(() => JSON.stringify(body.value));
  /** The body that was asked for: the live one, once it stops changing. */
  const asked = shallowRef(body.value);
  const askedKey = computed(() => JSON.stringify(asked.value));
  watchDebounced(key, () => (asked.value = body.value), {
    debounce: DEBOUNCE_MS,
  });

  const query = useQuery(
    computed(() => {
      const request = asked.value;
      return {
        queryKey: ["alert-preview", projectId, request],
        queryFn: async ({ signal }: { signal: AbortSignal }) => {
          if (request === null) return null;
          const { data } = await previewAlertRule({
            path: { projectId },
            body: request,
            signal,
            throwOnError: true,
          });
          return data;
        },
        enabled: request !== null,
        placeholderData: keepPreviousData,
        retry: false,
      };
    }),
  );

  const data = computed(() =>
    body.value === null ? null : (query.data.value ?? null),
  );
  const failed = computed(() => query.isError.value);

  return {
    range,
    chooseRange: (value: SeriesRange) => {
      range.value = value;
    },
    period,
    periods,
    choosePeriod: (value: Period) => {
      chosen.value = value;
    },
    data,
    loading: computed(
      () => body.value !== null && data.value === null && !failed.value,
    ),
    /** The data shown belongs to an earlier input: a new preview is on its way. */
    stale: computed(
      () => key.value !== askedKey.value || query.isPlaceholderData.value,
    ),
    failed,
    retry: () => void query.refetch(),
  };
}

export type ConditionPreview = ReturnType<typeof useConditionPreview>;
