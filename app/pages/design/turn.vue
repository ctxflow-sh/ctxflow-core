<script setup lang="ts">
/** Mockup: timeline of one turn. */
import { ChevronLeft } from "@lucide/vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import OmissionList from "@/components/views/OmissionList.vue";
import TurnHeader from "@/components/views/TurnHeader.vue";
import TurnTimeline from "@/components/views/TurnTimeline.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import StateSwitcher from "@/components/design/StateSwitcher.vue";
import {
  FEATURED_CONVERSATION,
  TURN_TABS,
  missingSignals,
  omissionSummaryFor,
  turnFor,
} from "@/design/fixtures";

useHead({ title: "Turn timeline · design · ctxflow" });
const { state, caps, to } = useDesignState();

const detail = computed(() => turnFor(state.value));
const summary = computed(() => omissionSummaryFor(state.value));
const missing = computed(() => ({
  tools: missingSignals(caps.value, ["S3"]),
  retrieval: missingSignals(caps.value, ["S4"]),
  usage: missingSignals(caps.value, ["S7"]),
}));
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <NuxtLink
      :to="to('/design/conversations')"
      class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
      data-testid="back-to-conversations"
    >
      <ChevronLeft class="size-4" /> Conversations
    </NuxtLink>
    <ViewHeader
      eyebrow="Observe · prod"
      :title="`Turn ${detail.turn.seq} of ${FEATURED_CONVERSATION.key}`"
      description="What the agent retrieved, which tools it called and how the answer relates to the context."
    />
    <StateSwitcher :state="state" />
    <EnvironmentGate :state="state" :caps="caps" keys-href="/projects">
      <div class="mb-6 flex flex-wrap gap-1.5" data-testid="turn-tabs">
        <span
          v-for="t in TURN_TABS"
          :key="t.id"
          :class="[
            'rounded-md border px-2.5 py-1 font-mono text-xs',
            t.seq === detail.turn.seq
              ? 'border-primary bg-accent text-accent-foreground'
              : 'border-border text-muted-foreground',
          ]"
          :aria-current="t.seq === detail.turn.seq ? 'step' : undefined"
          title="Mockup: only turn 4 has data"
          >Turn {{ t.seq }}</span
        >
      </div>
      <TurnHeader :turn="detail.turn" class="mb-8" />
      <div class="grid gap-8 lg:grid-cols-[minmax(0,1fr)_22rem]">
        <TurnTimeline
          :turn="detail.turn"
          :usage="detail.usage"
          :missing="missing"
        />
        <aside
          class="lg:sticky lg:top-6 lg:self-start"
          data-testid="turn-omissions"
        >
          <h2
            class="mb-3 font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
          >
            Omissions in this turn
          </h2>
          <OmissionList
            :omissions="detail.turn.omissions"
            :unavailable="
              summary.kinds.filter((k) => k.status === 'unavailable')
            "
          />
        </aside>
      </div>
    </EnvironmentGate>
  </div>
</template>
