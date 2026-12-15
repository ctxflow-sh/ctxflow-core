import { z } from "zod";
import { isoDateTime } from "./contract/conventions";

/**
 * Contract of `GET /api/environments/:environmentId/turns/:turnRef/text`: the
 * text of a turn where it helps (the prompt, the answer, the input and result of each tool call
 * and the text of each retrieved chunk), each with a state, so a missing text always says why.
 */

/**
 * - `stored`: the whole text is here.
 * - `truncated`: only its first bytes are here (per-attribute cap).
 * - `expired`: the retention of the project passed and the text was deleted.
 * - `over_cap`: not kept, the span had more text than the per-span cap.
 * - `not_received`: no text arrived for it («Store text» was off when it was sent, or the
 *   instrumentation does not record it).
 * - `not_shown`: stored, but left out of this response (it was full, or the call is past the cap).
 */
const textStateSchema = z.enum([
  "stored",
  "truncated",
  "expired",
  "over_cap",
  "not_received",
  "not_shown",
]);

const textValueSchema = z.object({
  state: textStateSchema,
  /** The text; null unless `stored` or `truncated`. */
  text: z.string().nullable(),
  /** The attribute it came from; null when `not_received`. */
  key: z.string().nullable(),
  /** Size of the whole value as received, in UTF-8 bytes; null when `not_received`. */
  bytes: z.number().nullable(),
  /** When the core received it (ISO 8601); null when `not_received`. */
  receivedAt: isoDateTime.nullable(),
});
export type TextValue = z.infer<typeof textValueSchema>;

/** Text of a retrieved item, by its rank in the call (`ContextItemView.rank`). */
const itemTextSchema = z.object({
  rank: z.number(),
  content: textValueSchema,
});
export type ItemText = z.infer<typeof itemTextSchema>;

/** Text of a tool call (`ToolCallView.id`): its input, its result and its error message. */
const toolCallTextSchema = z.object({
  toolCallId: z.string(),
  input: textValueSchema,
  output: textValueSchema,
  error: textValueSchema,
  items: z.array(itemTextSchema),
});
export type ToolCallText = z.infer<typeof toolCallTextSchema>;

export const turnTextSchema = z.object({
  /** «Store text» of the project now (it may have been different when the turn arrived). */
  storeText: z.boolean(),
  /** Days the project keeps text. */
  retentionDays: z.number(),
  prompt: textValueSchema,
  answer: textValueSchema,
  /** In the order of the turn detail; at most the first 100 (`toolCallsTruncated`). */
  toolCalls: z.array(toolCallTextSchema),
  /** True when the turn has more tool calls than the response covers. */
  toolCallsTruncated: z.boolean(),
});
export type TurnText = z.infer<typeof turnTextSchema>;
