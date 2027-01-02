// SPDX-License-Identifier: LicenseRef-ctxflow-SUL
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";
import { useQueryParam } from "@/composables/useQueryParam";
import type { ListAuditEventsData } from "@/generated/api/types.gen";
import { AUDIT_GROUPS } from "@/lib/audit.ee";
import { fromDateInput, isDay } from "@/lib/range";

export const AUDIT_PERIODS = [
  { id: "24h", label: "24 h", name: "24 hours", hours: 24 },
  { id: "7d", label: "7 days", name: "7 days", hours: 24 * 7 },
  { id: "30d", label: "30 days", name: "30 days", hours: 24 * 30 },
  { id: "custom", label: "Custom", name: "", hours: 0 },
] as const;

/** The period the list starts with: the server's own default window. */
const DEFAULT_PERIOD = "7d";

/** A filter the page keeps in the URL. */
type FilterKey = "period" | "from" | "to" | "who" | "what" | "project" | "item";

/** The filters of the audit log, kept in the URL, and the query of the API they make. */
export function useAuditFilters() {
  const route = useRoute();
  const router = useRouter();
  const param = useQueryParam();

  const period = computed(
    () =>
      AUDIT_PERIODS.find((p) => p.id === param("period")) ??
      AUDIT_PERIODS.find((p) => p.id === DEFAULT_PERIOD) ??
      AUDIT_PERIODS[0],
  );
  const fromDay = computed(() => param("from"));
  const toDay = computed(() => param("to"));

  /** A custom range that ends before it starts: nothing is asked until the days are in order. */
  const inverted = computed(
    () =>
      period.value.id === "custom" &&
      isDay(fromDay.value) &&
      isDay(toDay.value) &&
      fromDay.value > toDay.value,
  );

  /** Writes filters to the URL; an empty value removes the filter. */
  function set(change: Partial<Record<FilterKey, string>>): void {
    const next = Object.entries({ ...route.query, ...change }).filter(
      ([key, value]) =>
        value !== "" && !(key === "period" && value === DEFAULT_PERIOD),
    );
    void router.replace({ query: Object.fromEntries(next) });
  }

  function clear(): void {
    void router.replace({ query: {} });
  }

  /** The window: fixed when the period is chosen, so the pages of one period agree. */
  const window = computed<{ from?: string; to?: string }>(() => {
    if (period.value.id === DEFAULT_PERIOD) return {};
    if (period.value.id !== "custom")
      return {
        from: new Date(
          Date.now() - period.value.hours * 3_600_000,
        ).toISOString(),
      };
    const from = fromDay.value;
    const to = toDay.value;
    return {
      ...(isDay(from) && { from: fromDateInput(from, "from") }),
      ...(isDay(to) && { to: fromDateInput(to, "to") }),
    };
  });

  const query = computed<NonNullable<ListAuditEventsData["query"]>>(() => {
    const group = AUDIT_GROUPS.find((g) => g.id === param("what"));
    const who = param("who");
    const project = param("project");
    const item = param("item");
    return {
      ...window.value,
      ...(who !== "" && { actorId: who }),
      ...(group !== undefined && { targetType: group.targetType }),
      ...(project !== "" && { projectId: project }),
      ...(item !== "" && { target: item }),
    };
  });

  /** The CSV of what the filters show. */
  const exportHref = computed(() => {
    const search = new URLSearchParams();
    for (const [key, value] of Object.entries(query.value))
      for (const one of Array.isArray(value) ? value : [value])
        search.append(key, String(one));
    const text = search.toString();
    const suffix = text === "" ? "" : `?${text}`;
    return `/api/v1/organization/audit-events.csv${suffix}`;
  });

  return {
    period,
    fromDay,
    toDay,
    inverted,
    who: computed(() => param("who")),
    what: computed(() => param("what")),
    project: computed(() => param("project")),
    item: computed(() => param("item")),
    query,
    exportHref,
    set,
    clear,
  };
}

export type AuditFilters = ReturnType<typeof useAuditFilters>;
