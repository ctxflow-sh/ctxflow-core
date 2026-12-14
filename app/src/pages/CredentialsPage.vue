<script setup lang="ts">
/**
 * Credentials of the active organization: service keys (CI and automation), the personal access
 * tokens of the user, and a way to the ingest keys, which are managed per environment.
 */
import { useTitle } from "@vueuse/core";
import IngestKeysSection from "@/components/app/IngestKeysSection.vue";
import PersonalTokensSection from "@/components/app/PersonalTokensSection.vue";
import ServiceKeysSection from "@/components/app/ServiceKeysSection.vue";

useTitle("Credentials · ctxflow");
</script>

<template>
  <section
    class="mx-auto flex max-w-3xl flex-col gap-10"
    data-testid="credentials-page"
  >
    <div>
      <h1 class="text-2xl font-semibold tracking-[-0.02em]">Credentials</h1>
      <p class="text-sm text-muted-foreground">
        Keys and tokens that call the ctxflow API and send data.
      </p>
    </div>
    <ServiceKeysSection />
    <PersonalTokensSection />
    <IngestKeysSection />
  </section>
</template>
