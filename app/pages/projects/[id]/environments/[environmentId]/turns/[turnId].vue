<script setup lang="ts">
/** Timeline of one turn: retrieval with chunks, tool calls, the answer, and the omissions with their evidence. */
import { ChevronLeft } from "@lucide/vue";
import { z } from "zod";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import OmissionList from "@/components/views/OmissionList.vue";
import TurnHeader from "@/components/views/TurnHeader.vue";
import TurnTabs from "@/components/views/TurnTabs.vue";
import TurnTimeline from "@/components/views/TurnTimeline.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { missingSignals } from "@/lib/signals";

/** Turns of the conversation shown as tabs (a conversation has a handful). */
const MAX_TABS = 100;

const view = await useEnvironmentView();
const route = useRoute();
const parsed = z.coerce
  .number()
  .int()
  .positive()
  .safeParse(route.params.turnId);
if (!parsed.success) {
  throw createError({
    statusCode: 404,
    statusMessage: "Turn not found",
    fatal: true,
  });
}
const eid = encodeURIComponent(view.environmentId);
const { data: detail, error } = await useFetch(
  `/api/environments/${eid}/turns/${parsed.data}`,
);
if (error.value || !detail.value) {
  throw createError({
    statusCode: error.value?.statusCode ?? 404,
    statusMessage: "Turn not found",
    fatal: true,
  });
}
const turn = computed(() => detail.value ?? null);
const conversationId = detail.value.conversationId;
const { data: siblings } = await useFetch(
  `/api/environments/${eid}/conversations/${conversationId ?? 0}/turns`,
  { query: { limit: MAX_TABS }, immediate: conversationId !== null },
);
const turns = computed(() => siblings.value?.items ?? []);

useHead({ title: () => `Turn ${turn.value?.seq ?? ""} · ctxflow` });
const missing = computed(() => ({
  tools: missingSignals(view.caps.value, ["S3"]),
  retrieval: missingSignals(view.caps.value, ["S4"]),
  usage: missingSignals(view.caps.value, ["S7"]),
}));
</script>

<template>
  <div v-if="turn" class="mx-auto max-w-6xl">
    <NuxtLink
      :to="view.pathOf('conversations')"
      class="mb-3 inline-flex items-center gap-1 text-sm text-muted-foreground hover:text-foreground"
      data-testid="back-to-conversations"
    >
      <ChevronLeft class="size-4" /> Conversations
    </NuxtLink>
    <ViewHeader
      :eyebrow="`Observe · ${view.environment.slug}`"
      :title="
        turn.conversationKey === null
          ? `Turn ${turn.seq ?? turn.id}`
          : `Turn ${turn.seq ?? turn.id} of ${turn.conversationKey}`
      "
      description="What the agent retrieved, which tools it called and how the answer relates to the context."
    />
    <EnvironmentGate
      :state="view.state.value"
      :caps="view.caps.value"
      :keys-href="view.keysHref"
      @check="view.recheck"
    >
      <TurnTabs
        v-if="turns.length > 1"
        :turns="turns"
        :current-id="turn.id"
        :turn-to="(t) => view.pathOf(`turns/${t.id}`)"
      />
      <TurnHeader :turn="turn" class="mb-8" />
      <div class="grid gap-8 lg:grid-cols-[minmax(0,1fr)_22rem]">
        <TurnTimeline :turn="turn" :missing="missing" />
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
            :omissions="turn.omissions"
            :unavailable="turn.unavailableOmissions"
          />
        </aside>
      </div>
    </EnvironmentGate>
  </div>
</template>
