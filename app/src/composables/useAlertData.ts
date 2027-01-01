/** What the alerts pages read of a project: its rules, channels and the catalogue of metrics. */
import { useQueries, useQuery } from "@tanstack/vue-query";
import { computed, toValue, type MaybeRefOrGetter } from "vue";
import { useEntitlements } from "@/composables/useEntitlements";
import {
  listAlertChannelsOptions,
  listAlertMetricsOptions,
  listAlertRulesOptions,
  listProjectsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";

/** How often the state of the rules is read again while it is on screen. */
const RULES_POLL_MS = 30_000;
/** The limit on how many rules an organization may have. */
export const RULES_LIMIT = "alert_rules.max";

/** The rules of a project, of one environment or of all of them (`undefined`). */
export function useAlertRules(
  projectId: MaybeRefOrGetter<string>,
  environmentId: MaybeRefOrGetter<string | undefined>,
  enabled: MaybeRefOrGetter<boolean> = true,
) {
  return useQuery(
    computed(() => {
      const environment = toValue(environmentId);
      return {
        ...listAlertRulesOptions({
          path: { projectId: toValue(projectId) },
          query:
            environment === undefined ? {} : { environmentId: environment },
        }),
        enabled: toValue(enabled),
        refetchInterval: RULES_POLL_MS,
      };
    }),
  );
}

/** The channels of a project. */
export function useAlertChannels(projectId: string) {
  return useQuery(listAlertChannelsOptions({ path: { projectId } }));
}

/** What a rule can watch; it does not change while the page is open. */
export function useAlertMetrics(projectId: string) {
  return useQuery({
    ...listAlertMetricsOptions({ path: { projectId } }),
    staleTime: Infinity,
  });
}

/**
 * The rule limit of the organization and how many it has: the limit counts the rules of every project, so they are
 * added up. `max` is null without a limit, and then nothing is read.
 */
export function useRuleQuota() {
  const { getLimit } = useEntitlements();
  const max = computed(() => getLimit(RULES_LIMIT));
  const projects = useQuery(
    computed(() => ({
      ...listProjectsOptions(),
      enabled: max.value !== null,
    })),
  );
  const rules = useQueries({
    queries: computed(() =>
      max.value === null
        ? []
        : (projects.data.value ?? []).map((p) => ({
            ...listAlertRulesOptions({ path: { projectId: p.id }, query: {} }),
            refetchInterval: RULES_POLL_MS,
          })),
    ),
  });
  const count = computed(() => {
    if (projects.data.value === undefined) return null;
    let total = 0;
    for (const result of rules.value) {
      if (result.data === undefined) return null;
      total += result.data.length;
    }
    return total;
  });
  const reached = computed(
    () =>
      max.value !== null && count.value !== null && count.value >= max.value,
  );
  return { max, count, reached };
}
