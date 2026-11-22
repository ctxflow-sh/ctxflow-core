<script setup lang="ts">
/** Mockup: conversations list with filters and pagination. */
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import ConversationFilters from "@/components/views/ConversationFilters.vue";
import ConversationsTable from "@/components/views/ConversationsTable.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import StateSwitcher from "@/components/design/StateSwitcher.vue";
import type { ConversationFilters as Filters } from "@/components/views/types";
import { AGENTS, conversationsFor, missingSignals } from "@/design/fixtures";

useHead({ title: "Conversations · design · ctxflow" });
const { state, caps, to } = useDesignState();

const PAGE_SIZE = 5;
const filters = ref<Filters>({
  principalRef: "",
  agentId: null,
  from: "",
  to: "",
  dateMode: "started",
});
const pageIndex = ref(0);
watch(filters, () => (pageIndex.value = 0), { deep: true });

const filtered = computed(() =>
  conversationsFor(state.value).filter(
    (c) =>
      (filters.value.principalRef === "" ||
        (c.principalRef ?? "").includes(filters.value.principalRef)) &&
      (filters.value.agentId === null ||
        c.agent?.id === filters.value.agentId) &&
      (filters.value.from === "" ||
        c.lastSeen.slice(0, 10) >= filters.value.from) &&
      (filters.value.to === "" || c.lastSeen.slice(0, 10) <= filters.value.to),
  ),
);
const rows = computed(() =>
  filtered.value.slice(
    pageIndex.value * PAGE_SIZE,
    (pageIndex.value + 1) * PAGE_SIZE,
  ),
);
const missing = computed(() =>
  missingSignals(caps.value, ["S2", "S3", "S4", "S7"]),
);
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader
      eyebrow="Observe · prod"
      title="Conversations"
      description="Newest first. Open a conversation to see the timeline of its turns."
    />
    <StateSwitcher :state="state" />
    <EnvironmentGate :state="state" :caps="caps" keys-href="/projects">
      <UnavailableBanner
        v-if="missing.length > 0"
        class="mb-4"
        what="User, tool and omission columns"
        :missing="missing"
        testid="unavailable-conversation-columns"
      />
      <ConversationFilters
        v-model="filters"
        :agents="AGENTS"
        :disabled="{ user: missingSignals(caps, ['S2']).length > 0 }"
      />
      <ConversationsTable
        v-if="rows.length > 0"
        :rows="rows"
        :row-to="() => to('/design/turn')"
      />
      <p
        v-else
        class="rounded-lg border border-dashed border-border p-10 text-center text-sm text-muted-foreground"
        data-testid="conversations-no-match"
      >
        No conversation matches these filters.
      </p>
      <PaginationBar
        noun="conversations"
        :shown="rows.length"
        :has-newer="pageIndex > 0"
        :has-older="(pageIndex + 1) * PAGE_SIZE < filtered.length"
        @newer="pageIndex--"
        @older="pageIndex++"
      />
    </EnvironmentGate>
  </div>
</template>
