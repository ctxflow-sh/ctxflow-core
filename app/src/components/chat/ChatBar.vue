<script setup lang="ts">
/** The row above a conversation: the way back, its Chat, Detail and Scores tabs and "Send to queue". */
import { ChevronLeft } from "@lucide/vue";
import { useMediaQuery } from "@vueuse/core";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import ChatMeta from "@/components/chat/ChatMeta.vue";
import SendToQueue from "@/components/queues/SendToQueue.vue";
import LinkTabs from "@/components/views/LinkTabs.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import type { ChatAbout } from "@/lib/chat-links";
import type { TurnSelection } from "@/lib/queues";
import type { AnalyticsCost } from "@/generated/api/types.gen";

defineProps<{
  current: "chat" | "detail" | "scores";
  chatTo: RouteLocationRaw;
  detailTo: RouteLocationRaw;
  /** What "Send to queue" adds; null while it is not known. */
  selection: (() => TurnSelection) | null;
  /** What is added, for the dialog. */
  what: string;
  /** Who the conversation is with. */
  about?: ChatAbout[];
  /** What the conversation cost, said after who it is with. */
  cost?: AnalyticsCost | null;
}>();

const view = useEnvironmentView();
/** Below `lg` there is no room in the row: who the conversation is with and its cost go under it. */
const inRow = useMediaQuery("(min-width: 1024px)");
</script>

<template>
  <div class="shrink-0">
    <Toolbar>
      <template #leading>
        <RouterLink
          :to="view.pathOf('conversations')"
          class="-m-1 inline-flex items-center gap-0.5 rounded-sm p-1 text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
          data-testid="chat-conversations"
        >
          <ChevronLeft class="size-4" aria-hidden="true" />
          <span class="max-sm:sr-only">Conversations</span>
        </RouterLink>
        <LinkTabs
          :tabs="[
            { id: 'chat', label: 'Chat', to: chatTo },
            { id: 'detail', label: 'Detail', to: detailTo },
            {
              id: 'scores',
              label: 'Scores',
              to: { query: { view: 'scores' } },
            },
          ]"
          :current="current"
          label="Conversation views"
          testid="conversation-tabs"
          item-testid="conversation-tab-"
        />
        <ChatMeta v-if="inRow && about?.length" :about="about" :cost="cost" />
      </template>
      <template v-if="selection !== null" #trailing>
        <SendToQueue
          :project-id="view.projectId"
          :environment-id="view.environmentId"
          :selection="selection"
          :what="what"
        />
      </template>
    </Toolbar>
    <ChatMeta
      v-if="!inRow && about?.length"
      :about="about"
      :cost="cost"
      class="border-b border-border px-3 py-1"
    />
  </div>
</template>
