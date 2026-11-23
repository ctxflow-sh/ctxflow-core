<script setup lang="ts">
/** Mockup: usage overview, metrics M3, M4, M5, M8 and omissions. */
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import UsageOverview from "@/components/views/UsageOverview.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import StateSwitcher from "@/components/design/StateSwitcher.vue";
import { Badge } from "@/components/ui/badge";
import { metricsFor, omissionSummaryFor } from "@/design/fixtures";

useHead({ title: "Usage · design · ctxflow" });
const { state, caps } = useDesignState();
const metrics = computed(() => metricsFor(state.value));
const omissions = computed(() => omissionSummaryFor(state.value));
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader
      eyebrow="Observe · prod"
      title="Usage"
      description="How much of what the agent did and retrieved is accounted for. Every figure is a count over a count."
    >
      <Badge variant="outline" data-testid="usage-range">15 to 22 Nov</Badge>
      <Badge variant="outline">All agents</Badge>
    </ViewHeader>
    <StateSwitcher :state="state" />
    <EnvironmentGate :state="state" :caps="caps" keys-href="/projects">
      <UsageOverview :metrics="metrics" :omissions="omissions" />
    </EnvironmentGate>
  </div>
</template>
