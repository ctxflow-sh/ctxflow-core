<script setup lang="ts">
/** Signals S1 to S11 of the environment: which ones arrive, which stopped and what each one unlocks. */
import SignalCoverage from "@/components/views/SignalCoverage.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";

const env = await useEnvironmentView();
useHead({ title: () => `Signals · ${env.environmentName} · ctxflow` });
</script>

<template>
  <div class="mx-auto max-w-6xl">
    <ViewHeader
      :eyebrow="`Observe · ${env.environmentName}`"
      title="Signals"
      description="What the environment sends, what stopped and what each signal unlocks."
    />
    <SignalCoverage :caps="env.caps.value" />
  </div>
</template>
