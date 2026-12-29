<script setup lang="ts">
/** The conversation header of a turn: the conversation's name and totals, or the turn's own when it has none. */
import type { AnalyticsTurnDetailBody as TurnDetail } from "@/generated/api/types.gen";
import ConversationHeader from "@/components/views/ConversationHeader.vue";

defineProps<{ turn: TurnDetail }>();
</script>

<template>
  <ConversationHeader
    :user="turn.principalRef"
    :agent="turn.agent"
    :conversation-key="turn.conversationKey"
    :name="
      turn.conversation && {
        title: turn.conversation.title,
        topics: turn.conversation.topics,
        firstSeen: turn.conversation.firstSeen,
      }
    "
    :trace-id="turn.traceId"
    :trace-link="turn.span"
    :turn-count="turn.conversation?.turnCount ?? 1"
    :started-at="turn.conversation?.startedAt ?? turn.startedAt"
    :ended-at="turn.conversation?.endedAt ?? turn.endedAt"
    :omissions-by-kind="
      turn.conversation?.omissionsByKind ?? turn.omissionsByKind
    "
    :cost="turn.conversation?.cost ?? null"
  />
</template>
