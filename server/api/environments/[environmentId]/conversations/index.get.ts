import {
  conversationsQuerySchema,
  type ConversationSummary,
  type Page,
} from "#shared/agent-read";
import { listConversations } from "../../../../analytics/conversations";

/**
 * Conversations of an environment, newest first (keyset on first_seen, id), filtered by `agent`,
 * `user` (the user id as received) and `from` (inclusive) / `to` (exclusive); `dateMode` picks
 * whether they bound first_seen (`started`, default) or overlap the activity (`active`).
 */
export default defineEventHandler((event): Promise<Page<ConversationSummary>> =>
  readEnvironmentSlice(event, conversationsQuerySchema, listConversations),
);
