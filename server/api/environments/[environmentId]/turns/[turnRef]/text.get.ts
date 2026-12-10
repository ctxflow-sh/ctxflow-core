import { turnParamsSchema } from "#shared/agent-read";
import type { TurnText } from "#shared/turn-text";
import { turnText } from "../../../../../text/read";
import { loadTurn } from "../../../../../analytics/turns";

/** The text of one turn (ADR-014): prompt, answer, tool calls and retrieved items, with states. */
export default defineEventHandler(async (event): Promise<TurnText> => {
  const ctx = await requirePermission(event, { environment: ["read"] });
  const { environmentId, turnRef } = await getValidatedRouterParams(
    event,
    turnParamsSchema.parse,
  );
  const found = await withEnvironment(
    ctx,
    environmentId,
    async (tx, chain) => {
      const view = await loadTurn(tx, chain, turnRef);
      return view === null ? null : turnText(tx, chain, view);
    },
    { snapshot: true },
  );
  if (found === null) {
    throw createError({ statusCode: 404, statusMessage: "Turn not found" });
  }
  return found;
});
