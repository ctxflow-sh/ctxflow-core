<script setup lang="ts">
/**
 * Credentials of the active organization: service keys (CI and automation), the personal access
 * tokens of the user, the apps the user approved over OAuth, and a way to the ingest keys, which are managed per environment.
 */
import { useTitle } from "@vueuse/core";
import ConnectedAppsSection from "@/components/app/ConnectedAppsSection.vue";
import IngestKeysSection from "@/components/app/IngestKeysSection.vue";
import PersonalTokensSection from "@/components/app/PersonalTokensSection.vue";
import ServiceKeysSection from "@/components/app/ServiceKeysSection.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";

useTitle("Credentials · ctxflow");
</script>

<template>
  <section
    class="mx-auto flex max-w-3xl flex-col gap-10"
    data-testid="credentials-page"
  >
    <div>
      <ViewHeader title="Credentials" />
      <p class="text-sm text-muted-foreground">
        Keys and tokens that call the ctxflow API and send data.
      </p>
    </div>
    <ServiceKeysSection />
    <PersonalTokensSection />
    <ConnectedAppsSection />
    <IngestKeysSection />
  </section>
</template>
