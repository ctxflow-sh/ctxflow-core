import {
  conversationFiltersSchema,
  type IssueCounts,
} from "#shared/agent-read";
import { conversationIssueCounts } from "../../../../analytics/conversations";

/**
 * How many of the conversations that match the list filters (`agent`, `user`, `document`, `from`,
 * `to`, `dateMode`; the list filters without a page or `kind`) have at least one omission of each kind, and how many match in all. A kind the
 * environment cannot compute is null, never 0.
 */
export default defineEventHandler((event): Promise<IssueCounts> =>
  readEnvironmentSlice(
    event,
    conversationFiltersSchema,
    conversationIssueCounts,
  ),
);
