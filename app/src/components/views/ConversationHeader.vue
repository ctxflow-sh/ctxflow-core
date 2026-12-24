<script setup lang="ts">
/**
 * Conversation header: the conversation name, then who, which agent, when, how long, how many
 * turns, what it cost and the issue icons of the whole conversation. The conversation and trace ids are behind one popover with
 * copy buttons: never inline.
 */

import { RouterLink } from "vue-router";
import { computed } from "vue";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { Fingerprint } from "@lucide/vue";
import { displayName } from "#shared/display-name";
import CopyId from "@/components/app/CopyId.vue";
import CostAmount from "@/components/views/CostAmount.vue";
import IssueIcons from "@/components/views/IssueIcons.vue";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { formatDateTime, formatSeconds } from "@/lib/format";
import LedgerSeqLink from "@/components/ledger/LedgerSeqLink.vue";
import { spanTo } from "@/lib/trace-links";
import type {
  AnalyticsAgentRef as AgentRef,
  AnalyticsConversationTopics as ConversationTopics,
  AnalyticsCost as Cost,
  AnalyticsOmissionCounts as OmissionCounts,
  TraceSpanLink as SpanLink,
} from "@/generated/api/types.gen";

const props = defineProps<{
  user: string | null;
  agent: AgentRef | null;
  conversationKey: string | null;
  /** Facts of the conversation name; null when the turn names no conversation (then no name). */
  name: {
    title: string | null;
    topics: ConversationTopics;
    firstSeen: string;
  } | null;
  /** Trace id of the open turn. */
  traceId: string;
  /** Root span of the open turn in the trace explorer. */
  traceLink: SpanLink;
  /** Totals of the conversation, from the server (`TurnDetail.conversation`). */
  turnCount: number;
  startedAt: string | null;
  endedAt: string | null;
  omissionsByKind: OmissionCounts;
  cost: Cost | null;
}>();

const pathOf = useEnvPathOf();
const nameLabel = computed(() =>
  props.name === null
    ? null
    : displayName({
        kind: "conversation",
        sdkTitle: props.name.title,
        topics: props.name.topics,
        startedAt: props.name.firstSeen,
      }),
);

/** The fallback "Conversation · date": no declared title and nothing the conversation was about. */
const nameIsFallback = computed(
  () =>
    props.name !== null &&
    nameLabel.value?.origin === "derived" &&
    props.name.topics.documents.length === 0 &&
    props.name.topics.tools.length === 0,
);

const duration = computed(() =>
  props.startedAt === null || props.endedAt === null
    ? null
    : formatSeconds(
        (Date.parse(props.endedAt) - Date.parse(props.startedAt)) / 1000,
      ),
);
</script>

<template>
  <header
    class="flex shrink-0 flex-wrap items-center gap-x-6 gap-y-1 border-b border-border px-3.5 py-2"
    data-testid="conversation-header"
  >
    <div class="min-w-0 basis-full sm:basis-0 sm:flex-1">
      <p
        v-if="nameLabel"
        :class="[
          'line-clamp-2 font-medium break-words',
          nameIsFallback ? 'text-muted-foreground' : '',
        ]"
        :data-origin="nameLabel.origin"
        data-testid="conversation-name"
      >
        {{ nameLabel.label }}
      </p>
      <p
        class="text-sm text-muted-foreground tabular-nums max-sm:break-words sm:truncate"
        data-testid="conversation-meta"
      >
        <span v-if="user" data-testid="conversation-user">{{ user }}</span>
        <span v-else class="italic" data-testid="conversation-user-missing"
          >No user</span
        >
        <template v-if="agent">
          · {{ agent.name ?? agent.serviceName }}</template
        >
        <template v-if="startedAt"> · {{ formatDateTime(startedAt) }}</template>
        <template v-if="duration"> · {{ duration }}</template>
        · {{ turnCount }} {{ turnCount === 1 ? "turn" : "turns" }}
        <template v-if="cost && cost.amount !== null">
          · <CostAmount :cost="cost" data-testid="conversation-cost" />
        </template>
      </p>
    </div>
    <IssueIcons :counts="omissionsByKind" />
    <Popover>
      <PopoverTrigger
        class="ml-auto inline-flex size-8 items-center justify-center rounded-md text-muted-foreground outline-none sm:ml-0 hover:bg-accent hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
        aria-label="Conversation and trace ids"
        data-testid="conversation-ids"
      >
        <Fingerprint class="size-4" aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent align="end" class="flex w-auto flex-col gap-2 text-xs">
        <div v-if="conversationKey">
          <p class="text-muted-foreground">Conversation</p>
          <CopyId
            :value="conversationKey"
            label="conversation id"
            testid="conversation-key"
          />
        </div>
        <div>
          <p class="text-muted-foreground">Trace of this turn</p>
          <div class="flex items-center gap-3">
            <CopyId :value="traceId" label="trace id" testid="turn-trace" />
            <RouterLink
              :to="spanTo(pathOf, traceLink)"
              class="text-primary underline-offset-2 hover:underline"
              data-testid="turn-trace-link"
              >View trace</RouterLink
            >
            <LedgerSeqLink
              :seq="traceLink.ledgerSeq"
              testid="turn-trace-ledger-link"
            />
          </div>
        </div>
      </PopoverContent>
    </Popover>
  </header>
</template>
