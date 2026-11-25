/**
 * Contract of `GET /api/environments/:environmentId/turns/:turnId/text` (ADR-014, M13 T13): the
 * text of a turn where it helps (the prompt, the answer, the input and result of each tool call
 * and the text of each retrieved chunk), each with a state, so a missing text always says why.
 */

/**
 * - `stored`: the whole text is here.
 * - `truncated`: only its first bytes are here (per-attribute cap).
 * - `expired`: the retention of the project passed and the text was deleted.
 * - `over_cap`: not kept, the span had more text than the per-span cap.
 * - `not_received`: no text arrived for it (custody on, «Store text» off when it was sent, or the
 *   instrumentation does not record it).
 * - `not_shown`: stored, but left out of this response (it was full, or the call is past the cap).
 */
type TextState =
  | "stored"
  | "truncated"
  | "expired"
  | "over_cap"
  | "not_received"
  | "not_shown";

export interface TextValue {
  state: TextState;
  /** The text; null unless `stored` or `truncated`. */
  text: string | null;
  /** The attribute it came from; null when `not_received`. */
  key: string | null;
  /** Size of the whole value as received, in UTF-8 bytes; null when `not_received`. */
  bytes: number | null;
  /** When the core received it (ISO 8601); null when `not_received`. */
  receivedAt: string | null;
}

/** Text of a retrieved item, by its rank in the call (`ContextItemView.rank`). */
export interface ItemText {
  rank: number;
  content: TextValue;
}

/** Text of a tool call (`ToolCallView.id`): its input, its result and its error message. */
export interface ToolCallText {
  toolCallId: number;
  input: TextValue;
  output: TextValue;
  error: TextValue;
  items: ItemText[];
}

export interface TurnText {
  /** «Store text» of the project now (it may have been different when the turn arrived). */
  storeText: boolean;
  /** Days the project keeps text. */
  retentionDays: number;
  prompt: TextValue;
  answer: TextValue;
  /** In the order of the turn detail; at most the first 100 (`toolCallsTruncated`). */
  toolCalls: ToolCallText[];
  /** True when the turn has more tool calls than the response covers. */
  toolCallsTruncated: boolean;
}
