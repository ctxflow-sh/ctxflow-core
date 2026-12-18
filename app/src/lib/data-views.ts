import type { AnalyticsIndexHealthBody as IndexHealth } from "@/generated/api/types.gen";
/** Page state of a data view response: nothing to unlock, nothing to show, or figures to show. */

type ViewState = "unavailable" | "empty" | "ready";

/** Which of the three whole-page states an index health response is in. */
export function viewStateOf(data: IndexHealth): ViewState {
  const figures = [data.daily.status, data.lag.status];
  const stability = data.idStability.value ?? [];
  if (
    data.coverage.indexes.length > 0 ||
    figures.some((status) => status !== "unavailable") ||
    stability.some((r) => r.stability.status !== "unavailable")
  ) {
    return "ready";
  }
  return data.coverage.total.status === "unavailable" &&
    data.coverage.total.unlockedBy !== null
    ? "unavailable"
    : "empty";
}
