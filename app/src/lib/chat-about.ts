/** Who a conversation is with and how long it is, as the row above its tabs says it. */
import { conversationsTo, type ChatAbout } from "@/lib/chat-links";
import { agentLabel } from "@/lib/format";
import type { PathOf } from "@/lib/trace-links";
import type { SignalId } from "#shared/capabilities";
import type { AnalyticsChatBody } from "@/generated/api/types.gen";

type Head = Pick<
  AnalyticsChatBody,
  "conversationRef" | "principalRef" | "agent" | "turnCount"
>;

/** The names lead to their conversations where the list can filter by them; `at` is when this one started. */
export function chatAbout(
  view: { pathOf: PathOf; has: (needs: readonly SignalId[]) => boolean },
  head: Head,
  at: string | null,
): ChatAbout[] {
  // A lone turn is in no conversation: a filtered list would not hold it.
  const listed = head.conversationRef !== null;
  const parts: ChatAbout[] = [];
  const user = head.principalRef;
  if (user !== null)
    parts.push({
      id: "user",
      text: user,
      ...(listed && view.has(["identity"])
        ? {
            to: conversationsTo(view, { user }, at),
            name: `Conversations of end user ${user}`,
          }
        : {}),
    });
  if (head.agent !== null) {
    const agent = agentLabel(head.agent);
    parts.push({
      id: "agent",
      text: agent,
      ...(!listed || head.agent.id === ""
        ? {}
        : {
            to: conversationsTo(view, { agent: head.agent.id }, at),
            name: `Conversations with agent ${agent}`,
          }),
    });
  }
  parts.push({
    id: "turns",
    text: `${head.turnCount} ${head.turnCount === 1 ? "turn" : "turns"}`,
  });
  return parts;
}
