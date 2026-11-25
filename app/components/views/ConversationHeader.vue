<script setup lang="ts">
/**
 * Conversation header (M3): who, which agent, when, how long, how many turns and the issue
 * icons of the whole conversation. The conversation and trace ids are behind one popover with
 * copy buttons: never inline.
 */
import { Fingerprint } from "@lucide/vue";
import type { AgentRef, TurnSummary } from "#shared/agent-read";
import CopyId from "@/components/app/CopyId.vue";
import IssueIcons from "@/components/views/IssueIcons.vue";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import { formatDateTime, formatSeconds } from "@/lib/format";
import { sumCounts } from "@/lib/turn-view";

const props = defineProps<{
  user: string | null;
  agent: AgentRef | null;
  conversationKey: string | null;
  /** Trace id of the open turn. */
  traceId: string;
  turns: TurnSummary[];
  /** `turns` is every turn of the conversation; otherwise no total is shown. */
  complete: boolean;
}>();

const started = computed(() => props.turns[0]?.startedAt ?? null);
const duration = computed(() => {
  const end = props.turns.at(-1)?.endedAt ?? null;
  return started.value === null || end === null
    ? null
    : formatSeconds((Date.parse(end) - Date.parse(started.value)) / 1000);
});
const counts = computed(() =>
  sumCounts(props.turns.map((t) => t.omissionsByKind)),
);
</script>

<template>
  <header
    class="flex flex-wrap items-center gap-x-6 gap-y-2 rounded-lg border border-border bg-card px-4 py-3"
    data-testid="conversation-header"
  >
    <div class="min-w-0 basis-full sm:basis-0 sm:flex-1">
      <p class="truncate">
        <span v-if="user" class="font-medium" data-testid="conversation-user">{{
          user
        }}</span>
        <span
          v-else
          class="text-muted-foreground italic"
          data-testid="conversation-user-missing"
          >No user</span
        >
        <span v-if="agent" class="text-muted-foreground">
          · {{ agent.name ?? agent.serviceName }}</span
        >
      </p>
      <p
        v-if="complete"
        class="text-sm text-muted-foreground tabular-nums"
        data-testid="conversation-meta"
      >
        <template v-if="started">{{ formatDateTime(started) }}</template>
        <template v-if="duration"> · {{ duration }}</template>
        · {{ turns.length }} {{ turns.length === 1 ? "turn" : "turns" }}
      </p>
    </div>
    <IssueIcons v-if="complete" :counts="counts" />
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
          <CopyId :value="traceId" label="trace id" testid="turn-trace" />
        </div>
      </PopoverContent>
    </Popover>
  </header>
</template>
