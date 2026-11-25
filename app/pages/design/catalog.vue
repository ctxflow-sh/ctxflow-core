<script setup lang="ts">
/** Mockup: catalog of what the agent consulted. */
import CatalogTable from "@/components/views/CatalogTable.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import UnavailableBanner from "@/components/views/UnavailableBanner.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import StateSwitcher from "@/components/design/StateSwitcher.vue";
import {
  CHUNKS,
  DOCUMENTS,
  hasSignals,
  missingSignals,
} from "@/design/fixtures";

useHead({ title: "Consulted catalog · design · ctxflow" });
const { state, caps } = useDesignState();
const available = computed(() => hasSignals(caps.value, ["S4"]));
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader
      eyebrow="Observe · support-bot"
      title="Consulted catalog"
      description="Which documents and chunks the agent was handed, and how often the answer overlapped them."
    />
    <StateSwitcher :state="state" />
    <EnvironmentGate :state="state" :caps="caps" keys-href="/projects">
      <UnavailableBanner
        v-if="!available"
        what="The consulted catalog"
        :missing="missingSignals(caps, ['S4'])"
        testid="unavailable-catalog"
      />
      <CatalogTable
        v-else
        :page="DOCUMENTS"
        :chunks="{ sourceId: 'kb/refunds-policy', items: CHUNKS.items }"
        :missing-usage="missingSignals(caps, ['S7'])"
        conversations-path="/design/conversations"
      />
    </EnvironmentGate>
  </div>
</template>
