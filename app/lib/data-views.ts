/** Page state of a data view response: nothing to unlock, nothing to show, or figures to show. */
import type { IndexHealth } from "#shared/data-views";

export type ViewState = "unavailable" | "empty" | "ready";

/** Which of the three whole-page states an index health response is in. */
export function viewStateOf(data: IndexHealth): ViewState {
  if (data.coverage.indexes.length > 0 || data.daily.status !== "unavailable") {
    return "ready";
  }
  return data.coverage.total.status === "unavailable" &&
    data.coverage.total.unlockedBy !== null
    ? "unavailable"
    : "empty";
}
