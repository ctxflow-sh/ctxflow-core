<script setup lang="ts">
/** The Chat tab: of a conversation, or of a turn that has none. */
import { useTitle } from "@vueuse/core";
import { computed, watch } from "vue";
import type { RouteLocationRaw } from "vue-router";
import EdgePage from "@/components/app/EdgePage.vue";
import QueryState from "@/components/app/QueryState.vue";
import ChatBar from "@/components/chat/ChatBar.vue";
import ChatWorkspace from "@/components/chat/ChatWorkspace.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { useChat, type ChatSource } from "@/composables/useChat";
import {
  pageFailure,
  useEnvironmentView,
} from "@/composables/useEnvironmentView";
import { conversationsTo, type ChatAbout } from "@/lib/chat-links";

const props = defineProps<{
  source: ChatSource;
  /** The turn to open on. */
  startTurn: string | null;
  chatTo: RouteLocationRaw;
  /** The conversation of the address (null for none): a chat of another one is not shown under it. */
  expected?: string | null;
  /** The Detail tab, on the turn the chat was opened on or the first one. */
  detailTo: (turnRef: string | null) => RouteLocationRaw;
}>();
/** The turn of the address belongs to another conversation. */
const emit = defineEmits<{ elsewhere: [conversationRef: string | null] }>();

const view = useEnvironmentView();
const chat = useChat(view.environmentId, () =>
  view.ready.value ? props.source : null,
);
const failure = pageFailure(view, chat.query.error);
useTitle("Conversation · ctxflow");

const head = computed(() => chat.head.value);
const elsewhere = computed(
  () =>
    props.expected !== undefined &&
    head.value !== undefined &&
    head.value.conversationRef !== props.expected,
);
watch(
  elsewhere,
  (now) => {
    if (now) emit("elsewhere", head.value?.conversationRef ?? null);
  },
  { immediate: true },
);
const title = computed(() => head.value?.title ?? "Conversation");
/** Who the conversation is with: the names lead to their conversations where the list can filter by them. */
const about = computed<ChatAbout[]>(() => {
  const h = head.value;
  if (h === undefined) return [];
  const at = chat.turns.value[0]?.startedAt ?? null;
  // A lone turn is in no conversation: a filtered list would not hold it.
  const listed = h.conversationRef !== null;
  const parts: ChatAbout[] = [];
  const user = h.principalRef;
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
  if (h.agent !== null) {
    const agent = h.agent.name ?? h.agent.serviceName;
    parts.push({
      id: "agent",
      text: agent,
      ...(!listed || h.agent.id === ""
        ? {}
        : {
            to: conversationsTo(view, { agent: h.agent.id }, at),
            name: `Conversations with agent ${agent}`,
          }),
    });
  }
  parts.push({
    id: "turns",
    text: `${h.turnCount} ${h.turnCount === 1 ? "turn" : "turns"}`,
  });
  return parts;
});
const selection = computed(() => {
  const h = head.value;
  if (h === undefined) return null;
  const ref = h.conversationRef;
  if (ref !== null) return () => ({ conversationRef: ref });
  const traceIds = chat.turns.value.map((t) => t.traceId);
  return () => ({ traceIds });
});
</script>

<template>
  <EdgePage workspace>
    <QueryState
      :pending="view.pending.value || elsewhere"
      :error="failure"
      @retry="view.reload()"
    >
      <EnvironmentGate
        :state="view.state.value"
        :caps="view.caps.value"
        :keys-href="view.keysHref"
        :keys="view.keys.value"
        @check="view.recheck"
      >
        <ViewHeader :title="title" />
        <ChatBar
          current="chat"
          :chat-to="chatTo"
          :detail-to="
            detailTo(startTurn ?? chat.turns.value[0]?.turnRef ?? null)
          "
          :selection="selection"
          :what="
            head?.conversationRef === null
              ? 'this turn'
              : 'every turn of this conversation'
          "
          :about="about"
        />
        <ChatWorkspace
          :project-id="view.projectId"
          :environment-id="view.environmentId"
          :chat="chat"
          conversation-open
          :blind="false"
          :has="view.has"
          :start-turn="startTurn"
        />
      </EnvironmentGate>
    </QueryState>
  </EdgePage>
</template>
