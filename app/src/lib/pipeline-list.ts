/**
 * State of the pipeline run list that lives in the URL: the text search and filters, and the
 * grouping. Pure; the page reads and writes the query.
 */
import { PIPELINE_GROUP_BYS, type PipelineGroupBy } from "#shared/pipelines";

/** What "did not get through" means: shown next to the count of a run, a group and the Health figure. */
export const NOT_THROUGH_HINT =
  "Inputs of a failed step that no output was derived from and that no later successful run of the same step took. They never reached the next stage.";

/** URL params of the search and the filters; they are the query params of the API of the same name. */
export const PIPELINE_FILTER_KEYS = [
  "q",
  "name",
  "worker",
  "step",
  "artifactKind",
  "artifactRef",
] as const;
type PipelineFilterKey = (typeof PIPELINE_FILTER_KEYS)[number];
/** Every key holds text; `""` is no filter. */
export type PipelineFilterState = Record<PipelineFilterKey, string>;

/** The group by of a URL value, or null when absent or not one of them. */
export function groupByOf(raw: string): PipelineGroupBy | null {
  return PIPELINE_GROUP_BYS.find((g) => g === raw) ?? null;
}

export const GROUP_BY_LABELS: Record<PipelineGroupBy, string> = {
  name: "Pipeline",
  worker: "Worker",
  status: "Status",
  day: "Day",
};
