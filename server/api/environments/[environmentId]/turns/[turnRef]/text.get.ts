import type { TurnText } from "#shared/turn-text";
import { turnText } from "../../../../../text/read";

/** The text of one turn: prompt, answer, tool calls and retrieved items, with states. */
export default defineEventHandler((event): Promise<TurnText> =>
  readTurn(event, (tx, chain, view) => turnText(tx, chain, view)),
);
