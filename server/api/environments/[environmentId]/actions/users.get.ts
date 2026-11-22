import { actionUsersQuerySchema, type ActionUsersPage } from "#shared/actions";
import { listActionUsers } from "../../../../analytics/actions";

/**
 * Tool calls per end user (identity `user.id`) of an environment: calls, failures and remote/local
 * per user, most calls first (keyset), plus the explicit unattributed bucket. Filtered by `from`
 * (inclusive), `to` (exclusive) and `agent`. No verification of the user (M16).
 */
export default defineEventHandler((event): Promise<ActionUsersPage> =>
  readEnvironmentSlice(event, actionUsersQuerySchema, listActionUsers),
);
