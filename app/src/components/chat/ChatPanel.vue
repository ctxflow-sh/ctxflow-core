<script setup lang="ts">
/**
 * What stands beside a chat: the annotation of the selected answer and, below it, of the whole conversation;
 * or, in their place, the chunk, tool call or stored text that was opened. The forms stay mounted while something is
 * open, so what was typed is there on the way back.
 */
import { computed, ref } from "vue";
import ChatLinks from "@/components/chat/ChatLinks.vue";
import ChatOpened from "@/components/chat/ChatOpened.vue";
import ChatScores from "@/components/chat/ChatScores.vue";
import { answerLinks, type ChatLinkContext } from "@/lib/chat-links";
import { questionName } from "@/lib/turn-text";
import type { AnalyticsChatTurn } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  /** The selected answer. */
  turn: AnalyticsChatTurn;
  conversationRef: string | null;
  storeText: boolean;
  retentionDays: number;
  /** `chunk-<i>`, `tool-<i>` or `original-<text>` of the selected answer; null shows the annotation. */
  opened: string | null;
  /** The person's role can annotate. */
  annotate: boolean;
  /** The selected answer and the whole conversation can be annotated here. */
  answerOpen: boolean;
  /** What to say when no answer to annotate comes after the selected one. */
  lastHint?: string;
  conversationOpen: boolean;
  /** Why the answer cannot be annotated here. */
  context: string | null;
  fieldIds?: readonly string[];
  blocked?: string;
  /** The scores of others cannot be consulted yet. */
  blind: boolean;
  links: ChatLinkContext;
  /** The links open in a new tab. */
  newTab: boolean;
}>();
defineEmits<{ back: []; saved: [] }>();
const answerScores = ref<InstanceType<typeof ChatScores> | null>(null);
/** As a press of the save button of the annotation of the answer. */
defineExpose({
  pressSave: () => {
    answerScores.value?.pressSave();
  },
});
const related = computed(() => answerLinks(props.links, props.turn));
</script>

<template>
  <div class="flex min-w-0 flex-col gap-3" data-testid="chat-panel">
    <ChatOpened
      v-if="opened !== null"
      :key="`${turn.traceId}:${opened}`"
      :turn="turn"
      :what="opened"
      :annotate="annotate"
      :store-text="storeText"
      :retention-days="retentionDays"
      :links="links"
      :new-tab="newTab"
      @back="$emit('back')"
    />
    <div v-show="opened === null" class="flex min-w-0 flex-col gap-3">
      <h2 class="text-base font-semibold">
        {{ annotate ? "Your annotation" : "Scores" }}
      </h2>
      <p
        class="line-clamp-2 text-[13px] break-words text-muted-foreground"
        data-testid="chat-panel-for"
      >
        Answer to: {{ questionName(turn.question) }}
      </p>
      <ChatLinks :links="related" :new-tab="newTab" :blind="blind" />
      <p v-if="blind" class="text-[13px] text-muted-foreground">
        Scores of other people and of judges stay hidden until you finish.
      </p>
      <p
        v-if="context !== null"
        class="text-sm text-muted-foreground"
        data-testid="chat-panel-context"
      >
        {{ context }}
      </p>
      <section
        tabindex="-1"
        class="rounded-sm outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
        :aria-label="`Annotation of answer ${turn.seq}`"
        data-testid="chat-answer-scores"
        :data-trace="turn.traceId"
      >
        <ChatScores
          ref="answerScores"
          :key="turn.traceId"
          :project-id="projectId"
          :environment-id="environmentId"
          :target="{ traceId: turn.traceId }"
          :trace-ref="turn.traceRef"
          title="This answer"
          submit-label="Save and next answer"
          next-label="Next answer"
          :last-hint="lastHint"
          :form="annotate && answerOpen"
          :field-ids="fieldIds"
          :blocked="blocked"
          :scores="!blind"
          @saved="$emit('saved')"
        />
      </section>
      <section
        v-if="conversationRef !== null"
        class="flex flex-col gap-2 border-t border-border pt-3"
        data-testid="chat-conversation-scores"
      >
        <ChatScores
          :key="conversationRef"
          :project-id="projectId"
          :environment-id="environmentId"
          :target="{ conversationRef }"
          title="Whole conversation"
          submit-label="Save for the conversation"
          :form="annotate && conversationOpen"
          :blocked="blocked"
          :scores="!blind"
        />
        <p class="text-xs text-muted-foreground">
          About the conversation as a whole: it does not change with the answer
          you select.
        </p>
      </section>
    </div>
  </div>
</template>
