/** What the list groups by. A run can fall in several `worker` groups (and in two `status` groups), in one group of the others. */
export const PIPELINE_GROUP_BYS = ["name", "worker", "status", "day"] as const;
export type PipelineGroupBy = (typeof PIPELINE_GROUP_BYS)[number];
