/**
 * State of the pipeline run list that lives in the URL (7-3 annex): the text search and filters, and the
 * grouping. Pure; the page reads and writes the query.
 */
import { PIPELINE_GROUP_BYS, type PipelineGroupBy } from "#shared/pipelines";

/** URL params of the search and the filters; they are the query params of the API of the same name. */
export const PIPELINE_FILTER_KEYS = [
  "q",
  "name",
  "worker",
  "step",
  "artifactKind",
  "artifactRef",
] as const;
export type PipelineFilterKey = (typeof PIPELINE_FILTER_KEYS)[number];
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
