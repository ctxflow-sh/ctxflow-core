import {
  conversationParamsSchema,
  pageQuerySchema,
  type Page,
  type TurnSummary,
} from "#shared/agent-read";
import { conversationFacts } from "../../../../../analytics/conversations";
import {
  conversationOmissionKinds,
  countsByKind,
  omissionCountsOf,
} from "../../../../../analytics/omissions";
import { resolveConversationRef } from "../../../../../analytics/refs";
import { toTurnSummary } from "../../../../../analytics/turns";

/** Turns of a conversation in time order. The cursor is the ref of the last turn of the previous page. */
export default defineEventHandler(async (event): Promise<Page<TurnSummary>> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId, conversationRef } = await getValidatedRouterParams(
    event,
    conversationParamsSchema.parse,
  );
  const { limit, cursor } = await getValidatedQuery(
    event,
    pageQuerySchema.parse,
  );
  const found = await withEnvironment(ctx, environmentId, async (tx, chain) => {
    const key = await resolveConversationRef(tx, chain, conversationRef);
    if (key === null) return null;
    const { available } = await conversationOmissionKinds(tx, chain);
    const facts = (await conversationFacts(tx, chain, [key], available)).get(
      key,
    );
    if (facts === undefined || facts.turns.length === 0) return null;
    return { facts, available: new Set(available) };
  });
  if (found === null) {
    throw createError({
      statusCode: 404,
      statusMessage: "Conversation not found",
    });
  }
  const { facts, available } = found;
  const start =
    cursor === undefined
      ? 0
      : facts.turns.findIndex((t) => t.ref === cursor) + 1;
  if (cursor !== undefined && start === 0) {
    throw createError({ statusCode: 400, statusMessage: "Invalid cursor" });
  }
  const page = facts.turns.slice(start, start + limit);
  const last = page.at(-1);
  return {
    items: page.map((t, n) =>
      toTurnSummary(
        t,
        start + n + 1,
        omissionCountsOf(
          available,
          countsByKind(facts.omissions.get(t.ref) ?? []),
        ),
      ),
    ),
    nextCursor:
      last !== undefined && start + limit < facts.turns.length
        ? last.ref
        : null,
  };
});
