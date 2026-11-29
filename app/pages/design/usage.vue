<script setup lang="ts">
/** Mockup: usage overview, stale and delivered context, issues and trace quality. */
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import UsageOverview from "@/components/views/UsageOverview.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import StateSwitcher from "@/components/design/StateSwitcher.vue";
import { Badge } from "@/components/ui/badge";
import {
  deliveredFor,
  metricsFor,
  omissionSummaryFor,
} from "@/design/fixtures";

useHead({ title: "Usage · design · ctxflow" });
const { state, caps } = useDesignState();
const metrics = computed(() => metricsFor(state.value));
const omissions = computed(() => omissionSummaryFor(state.value));
const delivered = computed(() => deliveredFor(state.value));
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader title="Usage">
      <Badge variant="outline" data-testid="usage-range">15 to 22 Nov</Badge>
      <Badge variant="outline">All agents</Badge>
    </ViewHeader>
    <StateSwitcher :state="state" />
    <EnvironmentGate :state="state" :caps="caps" keys-href="/projects">
      <UsageOverview
        :metrics="metrics"
        :omissions="omissions"
        :delivered="delivered"
        :issue-counts="null"
        :range="{}"
        conversations-path="/design/conversations"
        documents-path="/design/catalog"
      />
    </EnvironmentGate>
  </div>
</template>
