<script setup lang="ts">
/**
 * Credentials of the active organization: service keys (CI and automation), the personal access
 * tokens of the user, the apps the user approved over OAuth, and a way to the ingest keys, which are managed per environment.
 */
import { useTitle } from "@vueuse/core";
import EdgePage from "@/components/app/EdgePage.vue";
import PageNote from "@/components/app/PageNote.vue";
import ConnectedAppsSection from "@/components/app/ConnectedAppsSection.vue";
import IngestKeysSection from "@/components/app/IngestKeysSection.vue";
import PersonalTokensSection from "@/components/app/PersonalTokensSection.vue";
import ServiceKeysSection from "@/components/app/ServiceKeysSection.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";

useTitle("Credentials · ctxflow");
</script>

<template>
  <EdgePage data-testid="credentials-page">
    <ViewHeader title="Credentials" />
    <PageNote
      >Keys and tokens that call the ctxflow API and send data.</PageNote
    >
    <!-- The panels draw their right and bottom lines; the negative margin hides the outer ones. -->
    <div class="overflow-hidden">
      <div class="-mr-px -mb-px grid lg:grid-cols-2">
        <ServiceKeysSection />
        <PersonalTokensSection />
        <ConnectedAppsSection />
        <IngestKeysSection />
      </div>
    </div>
  </EdgePage>
</template>
