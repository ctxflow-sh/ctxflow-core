import { actionCallsQuerySchema, type ActionCallPage } from "#shared/actions";
import { listActionCalls } from "../../../../analytics/actions";

/**
 * Tool calls of an environment, newest first (keyset on event time, call id), with status,
 * remote/local, conversation and turn. `user` keeps one user, `unattributed=true` the calls with
 * no user; plus `from`, `to` and `agent` as the other reads.
 */
export default defineEventHandler((event): Promise<ActionCallPage> =>
  readEnvironmentSlice(event, actionCallsQuerySchema, listActionCalls),
);
