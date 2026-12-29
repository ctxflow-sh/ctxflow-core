<script setup lang="ts">
/**
 * A conversation: the Chat tab (the address alone, or `?answer=<turnRef>` to open on a turn) and the Detail
 * tab (`?view=detail`) and the Scores tab (`?view=scores`). A link to a turn (`?turn=`, with or without a panel) opens Detail.
 */
import { computed, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import ChatScreen from "@/components/chat/ChatScreen.vue";
import ConversationScores from "@/components/scores/ConversationScores.vue";
import ConversationDetail from "@/components/views/ConversationDetail.vue";
import { provideAnnotationDrafts } from "@/composables/useAnnotationDrafts";
import { useLeaveWarning } from "@/composables/useLeaveWarning";
import { useQueryParam } from "@/composables/useQueryParam";
import { conversationView } from "@/lib/conversation-view";

const drafts = provideAnnotationDrafts();
useLeaveWarning(
  () => drafts.touched().length > 0,
  () => drafts.writing(),
);
const route = useRoute();
const router = useRouter();
const param = useQueryParam();
const conversationRef = computed(() => String(route.params.conversationRef));
const shown = computed(() => conversationView(route.query));
// The address says which tab is shown, so that dropping the turn does not change it.
watch(
  shown,
  ({ query }) => {
    if (query !== null) void router.replace({ query });
  },
  { immediate: true },
);
const answer = computed(() => param("answer") || null);
const source = computed(() =>
  answer.value === null
    ? { conversationRef: conversationRef.value }
    : { turnRef: answer.value },
);
const detailTo = (turnRef: string | null) => ({
  query: { view: "detail", ...(turnRef === null ? {} : { turn: turnRef }) },
});
</script>

<template>
  <ConversationDetail v-if="shown.tab === 'detail'" :key="conversationRef" />
  <ConversationScores
    v-else-if="shown.tab === 'scores'"
    :key="`scores-${conversationRef}`"
    :source="{ conversationRef }"
    :chat-to="{ query: {} }"
    :detail-to="detailTo(null)"
    :answer-to="(turnRef: string) => ({ query: { answer: turnRef } })"
    @elsewhere="router.replace({ query: {} })"
  />
  <ChatScreen
    v-else
    :key="conversationRef"
    :source="source"
    :start-turn="answer"
    :expected="conversationRef"
    :chat-to="{ query: route.query }"
    :detail-to="detailTo"
    @elsewhere="router.replace({ query: {} })"
  />
</template>
