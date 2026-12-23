<script setup lang="ts">
/** The row above a conversation: the way back, its Chat and Detail tabs and "Send to queue". */
import { ChevronLeft } from "@lucide/vue";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import SendToQueue from "@/components/queues/SendToQueue.vue";
import LinkTabs from "@/components/views/LinkTabs.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import type { TurnSelection } from "@/lib/queues";

defineProps<{
  current: "chat" | "detail";
  chatTo: RouteLocationRaw;
  detailTo: RouteLocationRaw;
  /** What "Send to queue" adds; null while it is not known. */
  selection: (() => TurnSelection) | null;
  /** What is added, for the dialog. */
  what: string;
  /** Who the conversation is with, when there is room. */
  meta?: string;
}>();

const view = useEnvironmentView();
</script>

<template>
  <Toolbar>
    <template #leading>
      <RouterLink
        :to="view.pathOf('conversations')"
        class="inline-flex items-center gap-0.5 rounded-sm text-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
        data-testid="chat-conversations"
      >
        <ChevronLeft class="size-4" aria-hidden="true" />
        <span class="max-sm:sr-only">Conversations</span>
      </RouterLink>
      <LinkTabs
        :tabs="[
          { id: 'chat', label: 'Chat', to: chatTo },
          { id: 'detail', label: 'Detail', to: detailTo },
        ]"
        :current="current"
        label="Conversation views"
        testid="conversation-tabs"
        item-testid="conversation-tab-"
      />
      <span
        v-if="meta"
        class="truncate text-xs text-muted-foreground max-md:hidden"
        data-testid="chat-meta"
        >{{ meta }}</span
      >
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
</template>
